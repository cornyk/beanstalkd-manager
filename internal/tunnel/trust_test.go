package tunnel

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Trusting a key: only a new one, into a private file, and the algorithms
// asked of the server afterwards match the recorded key.
func TestTrustHostKey(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "sub", "known_hosts")
	kh := KnownHosts{Trust: file}
	addr := &net.TCPAddr{IP: net.IPv4(10, 0, 0, 1), Port: 2222}
	for name, e := range map[string]*HostKeyError{"changed": {Host: "h:2222", Changed: true, key: key}, "no key": {Host: "h:2222"}} {
		if kh.TrustHostKey(e) == nil {
			t.Errorf("%s: must be refused", name)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a refused key was written")
	}
	if err := kh.TrustHostKey(&HostKeyError{Host: "h:2222", key: key}); err != nil {
		t.Fatal(err)
	}
	check, algorithms, err := kh.callback()
	if err != nil {
		t.Fatal(err)
	}
	if err := check("h:2222", addr, key); err != nil {
		t.Errorf("trusted key: %v", err)
	}
	if err := check("h:2222", addr, probeKey); err == nil || !err.(*HostKeyError).Changed {
		t.Errorf("another key of the host: %v", err)
	}
	if err := check("other:2222", addr, key); err == nil || err.(*HostKeyError).Changed {
		t.Errorf("another host: %v", err)
	}
	// RSA keys are used with the SHA-2 signatures; "ssh-rsa" alone would be
	// refused by current servers.
	if a := algorithms("h:2222", addr); len(a) != 3 || a[0] != ssh.KeyAlgoRSASHA512 {
		t.Errorf("algorithms %v", a)
	}

	before, _ := os.ReadFile(file)
	below := KnownHosts{Trust: filepath.Join(file, "x")} // a file where a folder should be
	if below.TrustHostKey(&HostKeyError{Host: "h", key: key}) == nil {
		t.Error("a file that cannot be written must be reported")
	}
	if (KnownHosts{Trust: t.TempDir()}).TrustHostKey(&HostKeyError{Host: "h", key: key}) == nil {
		t.Error("a folder instead of the file must be reported")
	}
	if after, _ := os.ReadFile(file); !bytes.Equal(before, after) {
		t.Error("the file changed")
	}
	os.WriteFile(file, []byte("not a known_hosts line\n"), 0o600)
	if _, _, err := kh.callback(); err == nil {
		t.Error("a broken known_hosts file must be reported, not ignored")
	}
}
