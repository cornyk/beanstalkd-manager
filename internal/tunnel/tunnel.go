// Package tunnel opens TCP connections through an SSH jump host.
//
// Host keys are checked against the user's ~/.ssh/known_hosts and the app's
// own known_hosts file. An unknown key is reported as a *HostKeyError so that
// the user can compare the fingerprint and trust it (TrustHostKey writes it
// to the app's file); a changed key is always refused.
package tunnel

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// AuthMode is how to log in to the jump host. Only that way is tried.
type AuthMode string

// Login methods.
const (
	AuthAgent    AuthMode = "agent"    // keys of the SSH agent, then ~/.ssh/id_ed25519, id_ecdsa, id_rsa
	AuthKey      AuthMode = "key"      // KeyFile (with Passphrase if encrypted)
	AuthPassword AuthMode = "password" // Password (also answers keyboard-interactive prompts)
)

// Config describes the jump host.
type Config struct {
	Host       string
	Port       int
	User       string
	Auth       AuthMode // empty means AuthAgent
	KeyFile    string
	Passphrase string
	Password   string
}

// Addr returns host:port of the jump host.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// HostKeyError means the jump host's key is not trusted yet (Changed false)
// or differs from the trusted one (Changed true: possibly an attack).
type HostKeyError struct {
	Host        string // host:port as written to known_hosts
	KeyType     string
	Fingerprint string // SHA256:...
	Changed     bool
	key         ssh.PublicKey
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("host key of %s changed (%s %s)", e.Host, e.KeyType, e.Fingerprint)
	}
	return fmt.Sprintf("unknown host key for %s (%s %s)", e.Host, e.KeyType, e.Fingerprint)
}

// Errors for missing or unusable credentials.
var (
	ErrNoAuth          = errors.New("no SSH credentials for the chosen login method")
	ErrNoAgentKeys     = errors.New("no SSH agent keys and no default keys in ~/.ssh")
	ErrNeedsPassphrase = errors.New("the private key is encrypted; set its passphrase")
)

// KnownHosts names the known_hosts files: Read are only read, Trust is read
// and receives newly trusted keys.
type KnownHosts struct {
	Read  []string
	Trust string
}

// DefaultKnownHosts returns ~/.ssh/known_hosts (read only) and trustFile.
func DefaultKnownHosts(trustFile string) KnownHosts {
	kh := KnownHosts{Trust: trustFile}
	if home, err := os.UserHomeDir(); err == nil {
		kh.Read = []string{filepath.Join(home, ".ssh", "known_hosts")}
	}
	return kh
}

// TrustHostKey adds the key of e to the trust file.
func (kh KnownHosts) TrustHostKey(e *HostKeyError) error {
	if e.Changed || e.key == nil {
		return errors.New("refusing to trust a changed host key")
	}
	if err := os.MkdirAll(filepath.Dir(kh.Trust), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(kh.Trust, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(e.Host)}, e.key)
	if _, err := f.WriteString(line + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// callback returns the host key check, and the key algorithms recorded for a
// host (nil when there are none). The algorithms must be offered to the
// server: otherwise it may present a key of another type than the recorded
// one (say ecdsa when known_hosts has ed25519), which would look like a
// changed key.
func (kh KnownHosts) callback() (ssh.HostKeyCallback, func(host string, remote net.Addr) []string, error) {
	var files []string
	for _, f := range append(append([]string{}, kh.Read...), kh.Trust) {
		if _, err := os.Stat(f); err == nil {
			files = append(files, f)
		}
	}
	var check ssh.HostKeyCallback
	if len(files) > 0 {
		var err error
		if check, err = knownhosts.New(files...); err != nil {
			return nil, nil, err
		}
	}
	algorithms := func(host string, remote net.Addr) []string {
		if check == nil {
			return nil
		}
		// Ask with a key that matches nothing: the error lists the recorded keys.
		var ke *knownhosts.KeyError
		if !errors.As(check(host, remote, probeKey), &ke) {
			return nil
		}
		var algos []string
		seen := map[string]bool{}
		for _, k := range ke.Want {
			for _, a := range algorithmsFor(k.Key.Type()) {
				if !seen[a] {
					seen[a] = true
					algos = append(algos, a)
				}
			}
		}
		return algos
	}
	return func(host string, remote net.Addr, key ssh.PublicKey) error {
		hke := &HostKeyError{Host: host, KeyType: key.Type(), Fingerprint: ssh.FingerprintSHA256(key), key: key}
		if check == nil {
			return hke
		}
		err := check(host, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) {
			hke.Changed = len(ke.Want) > 0
			return hke
		}
		return err
	}, algorithms, nil
}

// algorithmsFor maps a key type to the signature algorithms that use it.
func algorithmsFor(keyType string) []string {
	if keyType == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}
	return []string{keyType}
}

// probeKey is a public key that no known_hosts file contains.
var probeKey = func() ssh.PublicKey {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		panic(err)
	}
	return k
}()

// keepAlive is how often an idle tunnel is checked.
const keepAlive = 30 * time.Second

// Tunnel holds one SSH connection to the jump host and opens TCP connections
// through it. It reconnects when the SSH connection has been lost.
type Tunnel struct {
	cfg Config
	kh  KnownHosts

	mu     sync.Mutex
	client *ssh.Client
	closed bool
}

// New returns a tunnel; it connects on the first Dial.
func New(cfg Config, kh KnownHosts) *Tunnel {
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	return &Tunnel{cfg: cfg, kh: kh}
}

// Dial opens a TCP connection to addr as seen from the jump host.
func (t *Tunnel) Dial(ctx context.Context, addr string) (net.Conn, error) {
	for attempt := 0; ; attempt++ {
		client, err := t.connect(ctx)
		if err != nil {
			return nil, err
		}
		conn, err := client.DialContext(ctx, "tcp", addr)
		if err == nil {
			return conn, nil
		}
		var oe *ssh.OpenChannelError
		if errors.As(err, &oe) || ctx.Err() != nil || attempt > 0 {
			// The jump host answered: the target refused or is unreachable.
			return nil, err
		}
		// The SSH connection itself is gone: reconnect once.
		t.drop(client)
	}
}

// Check connects to the jump host (if not connected yet).
func (t *Tunnel) Check(ctx context.Context) error {
	_, err := t.connect(ctx)
	return err
}

func (t *Tunnel) connect(ctx context.Context) (*ssh.Client, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil, net.ErrClosed
	}
	if t.client != nil {
		return t.client, nil
	}
	hostKey, knownAlgorithms, err := t.kh.callback()
	if err != nil {
		return nil, err
	}
	auth, cleanup, err := authMethods(t.cfg)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", t.cfg.Addr())
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = nc.SetDeadline(time.Unix(1, 0)) })
	conn, chans, reqs, err := ssh.NewClientConn(nc, t.cfg.Addr(), &ssh.ClientConfig{
		User:              t.cfg.User,
		Auth:              auth,
		HostKeyCallback:   hostKey,
		HostKeyAlgorithms: knownAlgorithms(t.cfg.Addr(), nc.RemoteAddr()),
	})
	stop()
	if err != nil {
		nc.Close()
		var hke *HostKeyError
		if errors.As(err, &hke) {
			return nil, hke
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	client := ssh.NewClient(conn, chans, reqs)
	t.client = client
	go t.keepAlive(client)
	return client, nil
}

func (t *Tunnel) keepAlive(client *ssh.Client) {
	done := make(chan struct{})
	go func() { client.Wait(); close(done) }()
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-done:
			t.drop(client)
			return
		case <-tick.C:
			res := make(chan error, 1)
			go func() { _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); res <- err }()
			select {
			case err := <-res:
				if err != nil {
					t.drop(client)
					return
				}
			case <-time.After(keepAlive):
				t.drop(client)
				return
			}
		}
	}
}

// drop forgets client (if it is still the current one) and closes it.
func (t *Tunnel) drop(client *ssh.Client) {
	t.mu.Lock()
	if t.client == client {
		t.client = nil
	}
	t.mu.Unlock()
	client.Close()
}

// Close closes the SSH connection and every connection opened through it.
func (t *Tunnel) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	if t.client != nil {
		err := t.client.Close()
		t.client = nil
		return err
	}
	return nil
}

// ExpandHome replaces a leading ~ with the home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// authMethods returns the ways to log in for cfg.Auth (only that one), and a
// function that closes the agent connection once the handshake is over.
func authMethods(cfg Config) ([]ssh.AuthMethod, func(), error) {
	switch cfg.Auth {
	case AuthPassword:
		if cfg.Password == "" {
			return nil, nil, ErrNoAuth
		}
		pw := cfg.Password
		// Servers that log in through PAM only offer keyboard-interactive.
		return []ssh.AuthMethod{
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			}),
			ssh.Password(pw),
		}, func() {}, nil
	case AuthKey:
		if cfg.KeyFile == "" {
			return nil, nil, ErrNoAuth
		}
		signer, err := loadKey(ExpandHome(cfg.KeyFile), cfg.Passphrase)
		if err != nil {
			return nil, nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, func() {}, nil
	}

	// AuthAgent: the keys of the SSH agent, then the default keys in ~/.ssh
	// that need no passphrase (as the ssh command does).
	signers, cleanup := agentKeys()
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			if s, err := loadKey(filepath.Join(home, ".ssh", name), ""); err == nil {
				signers = append(signers, s)
			}
		}
	}
	if len(signers) == 0 {
		cleanup()
		return nil, nil, ErrNoAgentKeys
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, cleanup, nil
}

func loadKey(path, passphrase string) (ssh.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		return ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
	}
	s, err := ssh.ParsePrivateKey(data)
	var pme *ssh.PassphraseMissingError
	if errors.As(err, &pme) {
		return nil, ErrNeedsPassphrase
	}
	return s, err
}

// agentKeys returns the keys of the SSH agent (SSH_AUTH_SOCK), if one runs.
// The agent connection must stay open while the handshake signs with them;
// the returned function closes it. On Windows, OpenSSH's agent uses a named
// pipe, which is not supported.
func agentKeys() ([]ssh.Signer, func()) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" || runtime.GOOS == "windows" {
		return nil, func() {}
	}
	c, err := net.DialTimeout("unix", sock, 5*time.Second)
	if err != nil {
		return nil, func() {}
	}
	signers, err := agent.NewClient(c).Signers()
	if err != nil {
		c.Close()
		return nil, func() {}
	}
	return signers, func() { c.Close() }
}
