package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func validForm() Form {
	return Form{Name: "n", Host: "h"}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv(EnvConfigPath, "/some/where.yaml")
	if p, err := DefaultPath(); err != nil || p != "/some/where.yaml" {
		t.Fatalf("$%s: %q, %v", EnvConfigPath, p, err)
	}
	t.Setenv(EnvConfigPath, "")
	if runtime.GOOS != "linux" {
		return // other systems have other variables
	}
	t.Setenv("XDG_CONFIG_HOME", "/cfg")
	if p, err := DefaultPath(); err != nil || p != filepath.Join("/cfg", "beanstalkd-manager", "config.yaml") {
		t.Fatalf("default: %q, %v", p, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if _, err := DefaultPath(); err == nil {
		t.Fatal("no home folder: want an error")
	}
}

// Files that cannot be read or written are reported, nothing is lost.
func TestUnusableFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(file, "config.yaml") // a file where a folder should be
	if _, err := EnsureTemplate(below); err == nil {
		t.Error("EnsureTemplate below a file")
	}
	for _, p := range []string{dir, below} { // a folder is no config file either
		if _, err := Load(p); err == nil {
			t.Errorf("Load(%s) must fail", p)
		}
		if _, err := ReadForm(p, "n"); err == nil {
			t.Errorf("ReadForm(%s) must fail", p)
		}
		if err := SaveConnection(p, "", validForm()); err == nil {
			t.Errorf("SaveConnection(%s) must fail", p)
		}
		if err := DeleteConnection(p, "n"); err == nil {
			t.Errorf("DeleteConnection(%s) must fail", p)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".config-*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// EnsureTemplate writes the file once and only for its user.
func TestEnsureTemplate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "b", "config.yaml")
	if created, err := EnsureTemplate(p); err != nil || !created {
		t.Fatalf("first start: %v, %v", created, err)
	}
	if fi, err := os.Stat(p); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("mode: %v, %v", fi, err)
	}
	if err := os.WriteFile(p, []byte("connections: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if created, err := EnsureTemplate(p); err != nil || created || read(t, p) != "connections: []\n" {
		t.Fatalf("second start: %v, %v", created, err)
	}
}

// Valid but unusual files can be edited: empty ones, files with only comments,
// and files without a list of connections.
func TestEditEmptyFiles(t *testing.T) {
	for _, content := range []string{"", "# my notes\n", "connections:\n", "connections: null # none yet\n", "connections: # none yet\n", "connections: [] # none left\n", "connections: [  ] # x\n# end\n", "# a\n\n# b\nconnections: # c\n", "{}\n# end\n", "{}\n", "---\n"} {
		p := writeFile(t, content)
		if _, err := ReadForm(p, "n"); err == nil {
			t.Errorf("%q: ReadForm found a connection", content)
		}
		if err := SaveConnection(p, "", validForm()); err != nil {
			t.Errorf("%q: %v", content, err)
			continue
		}
		cfg, err := Load(p)
		if err != nil || len(cfg.Connections) != 1 || cfg.Connections[0].Name != "n" {
			t.Errorf("%q: saved as %q, %v", content, read(t, p), err)
		}
		for _, l := range strings.Split(content, "\n") {
			if i := strings.Index(l, "#"); i >= 0 && !strings.Contains(read(t, p), l[i:]) {
				t.Errorf("%q: a comment was lost: %q", content, read(t, p))
			}
		}
	}
}

// The app keeps known_hosts next to the config file.
func TestDir(t *testing.T) {
	t.Setenv(EnvConfigPath, filepath.Join("/some", "where.yaml"))
	if d, err := Dir(); err != nil || d != "/some" {
		t.Fatalf("Dir = %q, %v", d, err)
	}
	t.Setenv(EnvConfigPath, "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if _, err := Dir(); err == nil && runtime.GOOS == "linux" {
		t.Fatal("no home folder: want an error")
	}
}

// Ports are typed as text: shown again as typed, and refused when they are no
// number or out of range.
func TestSSHPort(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	f := validForm()
	f.UseSSH, f.SSHHost, f.SSHUser, f.AuthMode = true, "jump", "u", "agent"
	for _, tc := range []struct{ port, want string }{{" 2222 ", "2222"}, {"", "22"}} {
		f.SSHPort = tc.port
		old := ""
		if _, err := os.Stat(p); err == nil {
			old = "n"
		}
		if err := SaveConnection(p, old, f); err != nil {
			t.Fatalf("port %q: %v", tc.port, err)
		}
		c, err := Load(p)
		if err != nil || strconv.Itoa(c.Connections[0].SSH.Port) != tc.want {
			t.Fatalf("port %q: %+v, %v", tc.port, c, err)
		}
	}
	for _, bad := range []string{"x", "70000", "-1"} {
		f.SSHPort = bad
		if err := SaveConnection(p, "n", f); err == nil {
			t.Errorf("port %q was saved", bad)
		}
	}
}
