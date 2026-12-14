package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var sshForm = Form{
	Name: "Prod", Host: " 10.0.1.20 ", ReadOnly: true,
	UseSSH: true, AuthMode: AuthKey, SSHHost: "jump.example.com", SSHUser: "deploy", SSHKeyFile: "~/.ssh/id_ed25519",
	SSHPassphrase: "p@ss #1",
}

// Adding a connection to a fresh template keeps the explanatory comments and
// yields a config that loads with the new connection. Defaults are not written.
func TestSaveConnectionIntoTemplate(t *testing.T) {
	p := writeFile(t, TemplateFor("zh-CN"))
	if err := SaveConnection(p, "", sshForm); err != nil {
		t.Fatal(err)
	}
	out := read(t, p)
	for _, want := range []string{"# Beanstalkd 管理器配置文件", "# 字段说明：", "#     登录方式三选一"} {
		if !strings.Contains(out, want) {
			t.Errorf("comment %q lost:\n%s", want, out)
		}
	}
	if strings.Contains(out, "port:") {
		t.Errorf("default ports must not be written:\n%s", out)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := cfg.Connections[0]
	if len(cfg.Connections) != 1 || c.Host != "10.0.1.20" || !c.ReadOnly || c.SSH.Passphrase != "p@ss #1" || c.SSH.Port != 22 {
		t.Fatalf("loaded %+v %+v\n%s", c, c.SSH, out)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
}

// Editing one entry leaves the others (and their comments) alone, keeps the
// stored passwords when the form leaves them empty, and supports renaming.
func TestSaveConnectionEditAndRename(t *testing.T) {
	p := writeFile(t, `# my notes
connections:
  # local, do not touch
  - {name: local, host: 127.0.0.1}
  - name: prod   # behind the bastion
    host: 10.0.0.5
    ssh:
      host: bastion
      user: ops
      password: "keep-me"
`)
	f, err := ReadForm(p, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if f.SSHPassword != "" || !f.HasPassword || f.AuthMode != AuthPassword || !f.UseSSH || f.SSHHost != "bastion" {
		t.Fatalf("ReadForm must not return passwords: %+v", f)
	}
	f.Name, f.Port, f.SecretsFrom = "production", "11400", "prod"
	if err := SaveConnection(p, "prod", *f); err != nil {
		t.Fatal(err)
	}
	out := read(t, p)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	local, prod := cfg.Connections[0], cfg.Connections[1]
	if local.Name != "local" || local.SSH != nil {
		t.Errorf("untouched entry changed: %+v", local)
	}
	if prod.Name != "production" || prod.Port != 11400 || prod.SSH.Password != "keep-me" {
		t.Errorf("edited entry: %+v %+v", prod, prod.SSH)
	}
	for _, want := range []string{"# my notes", "# local, do not touch"} {
		if !strings.Contains(out, want) {
			t.Errorf("comment %q lost:\n%s", want, out)
		}
	}

	// Switching to key login removes the password; switching to the agent
	// removes the key file too.
	f.Name, f.SecretsFrom, f.AuthMode, f.SSHKeyFile, f.SSHPassphrase = "production", "production", AuthKey, "~/.ssh/ops", "pp"
	if err := SaveConnection(p, "production", *f); err != nil {
		t.Fatal(err)
	}
	if c, _ := Load(p); c.Connections[1].SSH.Password != "" || c.Connections[1].SSH.KeyFile != "~/.ssh/ops" || c.Connections[1].SSH.Passphrase != "pp" {
		t.Fatalf("key login: %+v", c.Connections[1].SSH)
	}
	f.SSHPassphrase = "" // keeps the stored passphrase
	if err := SaveConnection(p, "production", *f); err != nil {
		t.Fatal(err)
	}
	if c, _ := Load(p); c.Connections[1].SSH.Passphrase != "pp" {
		t.Fatalf("stored passphrase lost: %+v", c.Connections[1].SSH)
	}
	f.AuthMode = AuthAgent
	if err := SaveConnection(p, "production", *f); err != nil {
		t.Fatal(err)
	}
	if c, _ := Load(p); c.Connections[1].SSH.KeyFile != "" || c.Connections[1].SSH.Passphrase != "" || c.Connections[1].SSH.Auth() != AuthAgent {
		t.Fatalf("agent login: %+v", c.Connections[1].SSH)
	}
	f.UseSSH = false
	if err := SaveConnection(p, "production", *f); err != nil {
		t.Fatal(err)
	}
	if c, _ := Load(p); c.Connections[1].SSH != nil || strings.Contains(read(t, p), "bastion") {
		t.Fatalf("ssh not removed:\n%s", read(t, p))
	}
}

func TestSaveConnectionRejects(t *testing.T) {
	i18n.Set("zh-CN")
	base := "connections:\n  - {name: a, host: h}\n"
	cases := map[string]struct {
		file, old string
		form      Form
	}{
		"名称重复":                    {base, "", Form{Name: "a", Host: "x"}},
		"缺少 host":                 {base, "", Form{Name: "n"}},
		"port 需要是数字":              {base, "", Form{Name: "n", Host: "x", Port: "abc"}},
		"缺少 ssh.user":             {base, "", Form{Name: "n", Host: "x", UseSSH: true, SSHHost: "j"}},
		"缺少 ssh.password（密码登录）":   {base, "", Form{Name: "n", Host: "x", UseSSH: true, SSHHost: "j", SSHUser: "u", AuthMode: AuthPassword}},
		"缺少 ssh.key_file（私钥文件登录）": {base, "", Form{Name: "n", Host: "x", UseSSH: true, SSHHost: "j", SSHUser: "u", AuthMode: AuthKey}},
		"连接不存在":                   {base, "zz", Form{Name: "n", Host: "x"}},
		"请先在文本编辑器中修正":             {"connections: [", "", sshForm},
		"未知字段 hots":               {"connections: [{name: a, hots: 1}]", "", sshForm},
	}
	for want, tc := range cases {
		p := writeFile(t, tc.file)
		err := SaveConnection(p, tc.old, tc.form)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
		if got := read(t, p); got != tc.file {
			t.Errorf("%s: a rejected save must not change the file:\n%s", want, got)
		}
	}
}

func TestDeleteConnectionAndMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new", "config.yaml") // does not exist yet
	if err := SaveConnection(p, "", sshForm); err != nil {
		t.Fatal(err)
	}
	second := Form{Name: "Other", Host: "127.0.0.1"}
	if err := SaveConnection(p, "", second); err != nil {
		t.Fatal(err)
	}
	if err := DeleteConnection(p, "Prod"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil || len(cfg.Connections) != 1 || cfg.Connections[0].Name != "Other" {
		t.Fatalf("after delete: %+v, %v", cfg, err)
	}
	if err := DeleteConnection(p, "Prod"); err == nil {
		t.Error("deleting a missing connection must fail")
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
}

// Resolve fills in the stored passwords, so "Test" works while editing
// without retyping them, and applies the defaults.
func TestResolveAndDuplicate(t *testing.T) {
	p := writeFile(t, "connections:\n  - {name: a, host: h, ssh: {host: j, user: u, password: stored}}\n")
	f, err := ReadForm(p, "a")
	if err != nil {
		t.Fatal(err)
	}
	f.SecretsFrom = "a"
	c, err := Resolve(p, *f)
	if err != nil || c.SSH.Password != "stored" || c.Port != 11300 || c.SSH.Port != 22 {
		t.Fatalf("Resolve = %+v %+v, %v", c, c.SSH, err)
	}
	f.SSHPassword = "typed"
	if c, _ := Resolve(p, *f); c.SSH.Password != "typed" {
		t.Fatalf("a typed password wins, got %q", c.SSH.Password)
	}

	f.SSHPassword, f.Name, f.Host = "", "a copy", "other" // the copy keeps the stored password
	if err := SaveConnection(p, "", *f); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil || len(cfg.Connections) != 2 || cfg.Connections[1].SSH.Password != "stored" || cfg.Connections[1].Host != "other" {
		t.Fatalf("duplicate: %+v, %v", cfg, err)
	}
	f.SecretsFrom, f.Name = "missing", "x"
	if err := SaveConnection(p, "", *f); err == nil {
		t.Fatal("passwords from an unknown connection must fail")
	}
}

// A hand-written flow-style list ("connections: [{...}]") stays valid when the
// app appends an entry; the existing entry keeps its values.
func TestSaveConnectionIntoFlowStyleList(t *testing.T) {
	p := writeFile(t, "connections: [{name: a, host: h, port: 11301}]\n")
	if err := SaveConnection(p, "", sshForm); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("%v\n%s", err, read(t, p))
	}
	if len(cfg.Connections) != 2 || cfg.Connections[0].Port != 11301 || cfg.Connections[1].Name != "Prod" {
		t.Fatalf("connections = %+v\n%s", cfg.Connections, read(t, p))
	}
}
