package config

import (
	"strings"
	"testing"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`
connections:
  - name: " local "
    host: 127.0.0.1
  - name: prod
    host: 10.0.1.20
    port: 11301
    read_only: true
    ssh:
      host: jump.example.com
      user: deploy
      key_file: ~/.ssh/id_ed25519
  - name: v6
    host: "::1"
`))
	if err != nil {
		t.Fatal(err)
	}
	local, prod, v6 := cfg.Connections[0], cfg.Connections[1], cfg.Connections[2]
	if local.Name != "local" || local.Addr() != "127.0.0.1:11300" || local.SSH != nil || local.ReadOnly {
		t.Errorf("local = %+v", local)
	}
	if prod.Addr() != "10.0.1.20:11301" || !prod.ReadOnly || prod.SSH.Port != 22 || prod.SSH.User != "deploy" || prod.SSH.Auth() != AuthKey {
		t.Errorf("prod = %+v %+v", prod, prod.SSH)
	}
	if v6.Addr() != "[::1]:11300" {
		t.Errorf("v6 = %s", v6.Addr())
	}
}

func TestParseErrors(t *testing.T) {
	i18n.Set("zh-CN")
	for src, want := range map[string]string{
		"connections:\n  - {name: a}":                                                             "缺少 host",
		"connections:\n  - {host: h}":                                                             "第 1 个连接: 缺少 name",
		"connections:\n  - {name: a, host: \"tcp://h\"}":                                          "只填主机名或 IP",
		"connections:\n  - {name: a, host: \"h:11300\"}":                                          "不要带协议、路径或端口",
		"connections:\n  - {name: a, host: h, port: 70000}":                                       "port 需要在 1 到 65535 之间",
		"connections:\n  - {name: a, host: h, ssh: {host: j}}":                                    "缺少 ssh.user",
		"connections:\n  - {name: a, host: h, ssh: {user: u}}":                                    "缺少 ssh.host",
		"connections:\n  - {name: a, host: h}\n  - {name: a, host: h}":                            "连接名称重复",
		"connections:\n  - name: a\n    hots: h":                                                  "第 3 行：未知字段 hots",
		"connections:\n  - {name: a, host: h, ssh: {host: j, user: u, pw: x}}":                    "未知字段 pw",
		"connections:\n  - {name: a, host: h, ssh: {host: j, user: u, password: p, key_file: k}}": "只能填一个",
		"connections:\n  - {name: a, host: h, ssh: {host: j, user: u, passphrase: p}}":            "需要同时填写 ssh.key_file",
	} {
		_, err := Parse([]byte(src))
		if want == "" {
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", src, want, err)
		}
	}
}

func TestTemplatesParse(t *testing.T) {
	for _, lang := range i18n.Languages {
		cfg, err := Parse([]byte(TemplateFor(lang)))
		if err != nil || len(cfg.Connections) != 0 {
			t.Errorf("%s template: %v %+v", lang, err, cfg)
		}
		// The commented examples must be valid once uncommented.
		var lines []string
		for _, l := range strings.Split(TemplateFor(lang), "\n") {
			if strings.HasPrefix(l, "  # ") {
				l = "  " + strings.TrimPrefix(l, "  # ")
			}
			lines = append(lines, l)
		}
		cfg, err = Parse([]byte(strings.Join(lines, "\n")))
		if err != nil || len(cfg.Connections) != 2 || cfg.Connections[1].SSH == nil {
			t.Errorf("%s examples: %v %+v", lang, err, cfg)
		}
	}
}
