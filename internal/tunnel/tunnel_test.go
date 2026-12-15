package tunnel

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Integration tests against the SSH server of scripts/test.sh.

func sshEnv(t *testing.T) (cfg Config, target string) {
	t.Helper()
	addr := os.Getenv("BSM_TEST_SSH")
	if addr == "" {
		t.Skip("BSM_TEST_SSH not set; skipping integration test")
	}
	host, port, _ := strings.Cut(addr, ":")
	cfg = Config{Host: host, User: os.Getenv("BSM_TEST_SSH_USER")}
	if port != "22" {
		t.Fatalf("test SSH server must listen on 22, got %s", addr)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("HOME", t.TempDir()) // no ~/.ssh keys or known_hosts of the machine
	return cfg, os.Getenv("BSM_TEST_BEANSTALKD")
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

// stats sends "stats" through the tunnel and checks that beanstalkd answers.
func stats(t *testing.T, tun *Tunnel, target string) {
	t.Helper()
	c, err := tun.Dial(ctx(t), target)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()
	c.Write([]byte("stats\r\n"))
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "OK ") {
		t.Fatalf("stats through the tunnel: %q, %v", line, err)
	}
}

func TestIntegrationHostKeyTrustAndChange(t *testing.T) {
	cfg, target := sshEnv(t)
	cfg.Auth, cfg.Password = AuthPassword, os.Getenv("BSM_TEST_SSH_PASSWORD")
	kh := KnownHosts{Trust: filepath.Join(t.TempDir(), "known_hosts")}

	tun := New(cfg, kh)
	_, err := tun.Dial(ctx(t), target)
	var hke *HostKeyError
	if !errors.As(err, &hke) || hke.Changed || !strings.HasPrefix(hke.Fingerprint, "SHA256:") {
		t.Fatalf("first connection must ask to trust the host key, got %v", err)
	}
	if err := kh.TrustHostKey(hke); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(kh.Trust); fi.Mode().Perm() != 0o600 {
		t.Fatalf("known_hosts mode %v", fi.Mode())
	}
	stats(t, tun, target)
	tun.Close()

	// The same key read from ~/.ssh/known_hosts (read only) is trusted too.
	data, _ := os.ReadFile(kh.Trust)
	user := filepath.Join(t.TempDir(), "user_known_hosts")
	os.WriteFile(user, data, 0o600)
	tun = New(cfg, KnownHosts{Read: []string{user}, Trust: filepath.Join(t.TempDir(), "kh")})
	stats(t, tun, target)
	tun.Close()

	// A different key for the same host is refused and cannot be trusted.
	other := strings.Fields(string(data))
	other[2] = "AAAAC3NzaC1lZDI1NTE5AAAAIGb4gRlq8BWDtmK8hqzbEXnkg2vHE6Lmp2Bmh8sHqqmM"
	other[1] = "ssh-ed25519"
	os.WriteFile(kh.Trust, []byte(strings.Join(other, " ")+"\n"), 0o600)
	tun = New(cfg, kh)
	_, err = tun.Dial(ctx(t), target)
	if !errors.As(err, &hke) || !hke.Changed {
		t.Fatalf("changed host key must be refused, got %v", err)
	}
	if kh.TrustHostKey(hke) == nil {
		t.Fatal("a changed host key must not be trusted")
	}
}

func trusted(t *testing.T, cfg Config) KnownHosts {
	t.Helper()
	kh := KnownHosts{Trust: filepath.Join(t.TempDir(), "known_hosts")}
	pw := cfg
	pw.Auth, pw.KeyFile, pw.Password = AuthPassword, "", os.Getenv("BSM_TEST_SSH_PASSWORD")
	var hke *HostKeyError
	if err := New(pw, kh).Check(ctx(t)); !errors.As(err, &hke) {
		t.Fatalf("expected a host key prompt, got %v", err)
	}
	if err := kh.TrustHostKey(hke); err != nil {
		t.Fatal(err)
	}
	return kh
}

func TestIntegrationAuth(t *testing.T) {
	cfg, target := sshEnv(t)
	kh := trusted(t, cfg)
	keyFile := os.Getenv("BSM_TEST_SSH_KEY")

	key := cfg
	key.Auth, key.KeyFile = AuthKey, keyFile
	tun := New(key, kh)
	stats(t, tun, target)
	tun.Close()

	// Agent mode with no agent: the default key ~/.ssh/id_ed25519 is used.
	home, _ := os.UserHomeDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	data, _ := os.ReadFile(keyFile)
	defaultKey := filepath.Join(home, ".ssh", "id_ed25519")
	os.WriteFile(defaultKey, data, 0o600)
	agentCfg := cfg
	agentCfg.Auth = AuthAgent
	tun = New(agentCfg, kh)
	stats(t, tun, target)
	tun.Close()

	// Only the chosen method is used: a wrong password fails although the
	// default key would work.
	bad := cfg
	bad.Auth, bad.Password = AuthPassword, "wrong"
	if _, err := New(bad, kh).Dial(ctx(t), target); err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("wrong password: %v", err)
	}
	os.Remove(defaultKey)

	if _, err := New(agentCfg, kh).Dial(ctx(t), target); !errors.Is(err, ErrNoAgentKeys) {
		t.Fatalf("agent mode without agent or default keys: %v", err)
	}
	noPw := cfg
	noPw.Auth = AuthPassword
	if _, err := New(noPw, kh).Dial(ctx(t), target); !errors.Is(err, ErrNoAuth) {
		t.Fatalf("password mode without a password: %v", err)
	}
	missing := cfg
	missing.Auth, missing.KeyFile = AuthKey, "~/no-such-key"
	if _, err := New(missing, kh).Dial(ctx(t), target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing key file: %v", err)
	}
}

// Agent mode uses the keys of a running SSH agent.
func TestIntegrationAgent(t *testing.T) {
	cfg, target := sshEnv(t)
	kh := trusted(t, cfg)
	data, err := os.ReadFile(os.Getenv("BSM_TEST_SSH_KEY"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ssh.ParseRawPrivateKey(data)
	if err != nil {
		t.Fatal(err)
	}
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: raw}); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { agent.ServeAgent(keyring, c); c.Close() }()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)
	cfg.Auth = AuthAgent
	tun := New(cfg, kh)
	defer tun.Close()
	stats(t, tun, target)
}

func TestIntegrationReconnectAndTargetErrors(t *testing.T) {
	cfg, target := sshEnv(t)
	kh := trusted(t, cfg)
	cfg.Auth, cfg.Password = AuthPassword, os.Getenv("BSM_TEST_SSH_PASSWORD")
	tun := New(cfg, kh)
	defer tun.Close()
	stats(t, tun, target)

	// Simulate a dropped SSH connection: the next Dial reconnects.
	tun.mu.Lock()
	tun.client.Close()
	tun.mu.Unlock()
	stats(t, tun, target)

	host, _, _ := strings.Cut(target, ":")
	start := time.Now()
	if _, err := tun.Dial(ctx(t), host+":1"); err == nil || !strings.Contains(err.Error(), "connect failed") {
		t.Fatalf("closed port behind the jump host: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("refused connection took too long")
	}
	stats(t, tun, target) // the tunnel is still usable
}

// After the computer slept the SSH connection is dead but silent. Opening a
// connection must notice that quickly and log in again.
func TestIntegrationSilentTunnel(t *testing.T) {
	cfg, target := sshEnv(t)
	defer func(d time.Duration) { checkTimeout = d }(checkTimeout)
	checkTimeout = 500 * time.Millisecond
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var conns atomic.Int32
	var frozen atomic.Bool // the first connection stops carrying data
	sshd := net.JoinHostPort(cfg.Host, "22")
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", sshd)
			if err != nil {
				return
			}
			first := conns.Add(1) == 1
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						dst.Close()
						return
					}
					if !first || !frozen.Load() {
						dst.Write(buf[:n])
					}
				}
			}
			go pipe(in, out)
			go pipe(out, in)
		}
	}()
	addr := l.Addr().(*net.TCPAddr)
	cfg.Host, cfg.Port = "127.0.0.1", addr.Port
	cfg.Auth, cfg.Password = AuthPassword, os.Getenv("BSM_TEST_SSH_PASSWORD")
	kh := trusted(t, cfg)
	conns.Store(0)
	tun := New(cfg, kh)
	defer tun.Close()
	stats(t, tun, target)
	old := tun.client
	later := func() {
		tun.mu.Lock()
		tun.seen = tun.seen.Add(-time.Hour)
		tun.mu.Unlock()
	}
	later()
	stats(t, tun, target)
	if tun.client != old {
		t.Fatal("a tunnel that still answers must be kept")
	}
	later()
	frozen.Store(true)
	start := time.Now()
	stats(t, tun, target)
	if d := time.Since(start); d > 5*time.Second || tun.client == old {
		t.Fatalf("a silent tunnel must be replaced quickly (%v)", d)
	}
}

// Close must not wait for a jump host that accepts connections but never
// answers, and must end the attempt.
func TestCloseWhileConnecting(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	tun := New(Config{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "u", Auth: AuthPassword, Password: "p"},
		KnownHosts{Trust: filepath.Join(t.TempDir(), "known_hosts")})
	res := make(chan error, 2)
	for range 2 {
		go func() { _, err := tun.Dial(ctx(t), "127.0.0.1:1"); res <- err }()
	}
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	tun.Close()
	for range 2 {
		if err := <-res; !errors.Is(err, net.ErrClosed) {
			t.Errorf("Dial on a closed tunnel: %v", err)
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Close took %v", d)
	}
}

func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := ExpandHome("~/.ssh/id"); got != filepath.Join(home, ".ssh/id") {
		t.Fatal(got)
	}
	if got := ExpandHome("/abs/~x"); got != "/abs/~x" {
		t.Fatal(got)
	}
}

// A known_hosts entry of one key type must be accepted even if the client
// would otherwise negotiate another type the server also has.
func TestIntegrationKnownHostsOtherKeyType(t *testing.T) {
	cfg, target := sshEnv(t)
	cfg.Auth, cfg.Password = AuthPassword, os.Getenv("BSM_TEST_SSH_PASSWORD")
	addr := net.JoinHostPort(cfg.Host, "22")
	// Learn the server's ed25519 key (as OpenSSH, which prefers it, would record).
	var ed ssh.PublicKey
	c, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User: cfg.User, Auth: []ssh.AuthMethod{ssh.Password(cfg.Password)},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback:   func(_ string, _ net.Addr, k ssh.PublicKey) error { ed = k; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	user := filepath.Join(t.TempDir(), "known_hosts")
	os.WriteFile(user, []byte(knownhosts.Line([]string{knownhosts.Normalize(addr)}, ed)+"\n"), 0o600)

	tun := New(cfg, KnownHosts{Read: []string{user}, Trust: filepath.Join(t.TempDir(), "kh")})
	defer tun.Close()
	stats(t, tun, target)
}
