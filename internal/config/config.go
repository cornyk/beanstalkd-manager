// Package config locates, loads and validates the local connection config file.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// EnvConfigPath overrides the config file location.
const EnvConfigPath = "BSM_CONFIG"

// Default ports.
const (
	DefaultPort    = 11300
	DefaultSSHPort = 22
)

// Config is the top-level structure of the config file.
type Config struct {
	Connections []Connection `yaml:"connections"`
}

// Connection describes one beanstalkd server, reached directly or through an
// SSH jump host.
type Connection struct {
	Name     string `yaml:"name"`
	Host     string `yaml:"host"` // as seen from the jump host when SSH is set
	Port     int    `yaml:"port,omitempty"`
	ReadOnly bool   `yaml:"read_only,omitempty"`
	SSH      *SSH   `yaml:"ssh,omitempty"`
}

// Login methods for the jump host. The method follows from the fields that
// are set: password, key_file, or neither (the SSH agent and default keys).
const (
	AuthAgent    = "agent"
	AuthKey      = "key"
	AuthPassword = "password"
)

// SSH describes the jump host.
type SSH struct {
	Host       string `yaml:"host"`
	Port       int    `yaml:"port,omitempty"`
	User       string `yaml:"user"`
	KeyFile    string `yaml:"key_file,omitempty"`
	Passphrase string `yaml:"passphrase,omitempty"`
	Password   string `yaml:"password,omitempty"`
}

// Parse decodes and validates config data and fills in defaults. Unknown
// keys are rejected so that typos (e.g. "hots") are reported instead of
// silently ignored.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, i18n.Errorf("cfg.parse", friendlyYAMLError(err))
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// validate normalizes every connection and checks that names are unique.
func (cfg *Config) validate() error {
	seen := map[string]bool{}
	for i := range cfg.Connections {
		c := &cfg.Connections[i]
		if err := c.Normalize(); err != nil {
			label := c.Name
			if label == "" {
				label = i18n.T("cfg.nth", i+1)
			}
			return fmt.Errorf("%s: %w", label, err)
		}
		if seen[c.Name] {
			return i18n.Errorf("cfg.dup", c.Name)
		}
		seen[c.Name] = true
	}
	return nil
}

// Load reads and parses the config file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Find returns the connection with the given name.
func (c *Config) Find(name string) (*Connection, error) {
	for i := range c.Connections {
		if c.Connections[i].Name == name {
			return &c.Connections[i], nil
		}
	}
	return nil, i18n.Errorf("cfg.notfound", name)
}

// Addr returns host:port of the beanstalkd server.
func (c *Connection) Addr() string {
	return joinHostPort(c.Host, c.Port)
}

func joinHostPort(host string, port int) string {
	if strings.Contains(host, ":") { // IPv6
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

var badHost = regexp.MustCompile(`[\s/@]|://`)

func checkHost(h, field string) error {
	if h == "" {
		return i18n.Errorf("cfg.nohost", field)
	}
	if badHost.MatchString(h) || strings.HasPrefix(h, "[") || strings.Count(h, ":") == 1 { // host:port
		return i18n.Errorf("cfg.badhost", field, h)
	}
	return nil
}

func checkPort(p *int, def int, field string) error {
	if *p == 0 {
		*p = def
	}
	if *p < 1 || *p > 65535 {
		return i18n.Errorf("cfg.badport", field, *p)
	}
	return nil
}

// Normalize trims fields, validates them and applies the defaults.
func (c *Connection) Normalize() error {
	c.Name = strings.TrimSpace(c.Name)
	c.Host = strings.TrimSpace(c.Host)
	if c.Name == "" {
		return i18n.Errorf("cfg.noname")
	}
	if err := checkHost(c.Host, "host"); err != nil {
		return err
	}
	if err := checkPort(&c.Port, DefaultPort, "port"); err != nil {
		return err
	}
	if s := c.SSH; s != nil {
		s.Host = strings.TrimSpace(s.Host)
		s.User = strings.TrimSpace(s.User)
		s.KeyFile = strings.TrimSpace(s.KeyFile)
		if err := checkHost(s.Host, "ssh.host"); err != nil {
			return err
		}
		if err := checkPort(&s.Port, DefaultSSHPort, "ssh.port"); err != nil {
			return err
		}
		if s.User == "" {
			return i18n.Errorf("cfg.nouser")
		}
		if s.Password != "" && s.KeyFile != "" {
			return i18n.Errorf("cfg.authboth")
		}
		if s.Passphrase != "" && s.KeyFile == "" {
			return i18n.Errorf("cfg.passphrasenokey")
		}
	}
	return nil
}

// Auth returns the login method: AuthPassword, AuthKey or AuthAgent.
func (s *SSH) Auth() string {
	switch {
	case s.Password != "":
		return AuthPassword
	case s.KeyFile != "":
		return AuthKey
	}
	return AuthAgent
}

var unknownField = regexp.MustCompile(`^line (\d+): field (\S+) not found in type \S+$`)

// friendlyYAMLError rewrites decoder errors that mention Go types, such as
// "line 5: field hots not found in type config.Connection", into
// "line 5: unknown field hots".
func friendlyYAMLError(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	msgs := make([]string, 0, len(te.Errors))
	for _, e := range te.Errors {
		if m := unknownField.FindStringSubmatch(e); m != nil {
			e = i18n.T("cfg.unknownfield", m[1], m[2])
		}
		msgs = append(msgs, e)
	}
	return errors.New(strings.Join(msgs, "; "))
}

// Dir returns the directory of the app's files: the config file's directory.
func Dir() (string, error) {
	p, err := DefaultPath()
	if err != nil {
		return "", err
	}
	return filepath.Dir(p), nil
}

// DefaultPath returns $BSM_CONFIG, or <user config dir>/beanstalkd-manager/config.yaml.
func DefaultPath() (string, error) {
	if p := os.Getenv(EnvConfigPath); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "beanstalkd-manager", "config.yaml"), nil
}

// EnsureTemplate writes a commented template (in the current UI language) when
// path does not exist yet, and reports whether it did so.
func EnsureTemplate(path string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if err := os.WriteFile(path, []byte(TemplateFor(i18n.Current())), 0o600); err != nil {
		return false, err
	}
	return true, nil
}
