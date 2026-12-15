package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// Form is a connection as edited in the app. It never carries the stored
// passwords: those fields are input only. Leaving them empty keeps the stored
// values (of SecretsFrom); the Clear flags remove them.
type Form struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     string `json:"port"` // empty: default
	ReadOnly bool   `json:"readOnly"`

	UseSSH          bool   `json:"useSsh"`
	AuthMode        string `json:"authMode"` // agent | key | password
	SSHHost         string `json:"sshHost"`
	SSHPort         string `json:"sshPort"`
	SSHUser         string `json:"sshUser"`
	SSHKeyFile      string `json:"sshKeyFile"`
	SSHPassphrase   string `json:"sshPassphrase"`
	SSHPassword     string `json:"sshPassword"`
	ClearPassphrase bool   `json:"clearPassphrase"`
	ClearPassword   bool   `json:"clearPassword"`

	// SecretsFrom names a stored connection whose passwords fill empty
	// password fields: the connection being edited, or the one being duplicated.
	SecretsFrom   string `json:"secretsFrom"`
	HasPassphrase bool   `json:"hasPassphrase"` // output: a passphrase is stored
	HasPassword   bool   `json:"hasPassword"`   // output: a password is stored
}

// ReadForm returns the stored connection name for editing, without passwords.
func ReadForm(path, name string) (*Form, error) {
	doc, err := loadDoc(path)
	if err != nil {
		return nil, err
	}
	_, old, err := findEntry(doc, name)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, i18n.Errorf("cfg.notfound", name)
	}
	f := &Form{Name: old.Name, Host: old.Host, Port: portText(old.Port), ReadOnly: old.ReadOnly}
	if s := old.SSH; s != nil {
		f.UseSSH, f.SSHHost, f.SSHPort, f.SSHUser, f.SSHKeyFile = true, s.Host, portText(s.Port), s.User, s.KeyFile
		f.AuthMode = s.Auth()
		f.HasPassphrase, f.HasPassword = s.Passphrase != "", s.Password != ""
	}
	return f, nil
}

func portText(p int) string {
	if p == 0 {
		return ""
	}
	return strconv.Itoa(p)
}

func parsePort(s, field string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	p, err := strconv.Atoi(s)
	if err != nil {
		return 0, i18n.Errorf("cfg.badporttext", field, s)
	}
	return p, nil
}

// clone returns a deep copy of c (Normalize must not change what is written).
func (c *Connection) clone() *Connection {
	out := *c
	if c.SSH != nil {
		s := *c.SSH
		out.SSH = &s
	}
	return &out
}

// Resolve turns a form into a validated connection with defaults applied,
// taking the stored secrets of f.SecretsFrom where the form leaves them empty.
// It is used to test a connection before saving it.
func Resolve(path string, f Form) (*Connection, error) {
	c, err := fromForm(path, f)
	if err != nil {
		return nil, err
	}
	if err := c.Normalize(); err != nil {
		return nil, err
	}
	return c, nil
}

// SaveConnection replaces connection oldName with f, or appends f when oldName
// is empty. Only that entry of the file is rewritten: comments and the other
// connections are kept. The file must be valid before and after the change.
func SaveConnection(path, oldName string, f Form) error {
	c, err := fromForm(path, f)
	if err != nil {
		return err
	}
	if err := c.clone().Normalize(); err != nil {
		return err
	}
	doc, err := loadDoc(path)
	if err != nil {
		return err
	}
	seq := connectionsSeq(doc)
	idx := -1
	if oldName != "" {
		if idx, _, err = findEntry(doc, oldName); err != nil {
			return err
		}
		if idx < 0 {
			return i18n.Errorf("cfg.notfound", oldName)
		}
	}
	var node yaml.Node
	if err := node.Encode(c); err != nil {
		return err
	}
	if idx >= 0 {
		old := seq.Content[idx]
		node.HeadComment, node.LineComment, node.FootComment = old.HeadComment, old.LineComment, old.FootComment
		seq.Content[idx] = &node
	} else {
		seq.Content = append(seq.Content, &node)
	}
	return writeDoc(path, doc)
}

// DeleteConnection removes connection name from the file.
func DeleteConnection(path, name string) error {
	doc, err := loadDoc(path)
	if err != nil {
		return err
	}
	idx, _, err := findEntry(doc, name)
	if err != nil {
		return err
	}
	if idx < 0 {
		return i18n.Errorf("cfg.notfound", name)
	}
	seq := connectionsSeq(doc)
	seq.Content = append(seq.Content[:idx], seq.Content[idx+1:]...)
	return writeDoc(path, doc)
}

// fromForm builds the connection to store: trimmed fields, and the stored
// passwords of f.SecretsFrom where the form leaves them empty.
func fromForm(path string, f Form) (*Connection, error) {
	c := &Connection{
		Name:     strings.TrimSpace(f.Name),
		Host:     strings.TrimSpace(f.Host),
		ReadOnly: f.ReadOnly,
	}
	var err error
	if c.Port, err = parsePort(f.Port, "port"); err != nil {
		return nil, err
	}
	if !f.UseSSH {
		return c, nil
	}
	s := &SSH{
		Host: strings.TrimSpace(f.SSHHost),
		User: strings.TrimSpace(f.SSHUser),
	}
	if s.Port, err = parsePort(f.SSHPort, "ssh.port"); err != nil {
		return nil, err
	}
	// Only the fields of the chosen login method are kept, so that switching
	// methods in the app removes the others from the file.
	var old *SSH
	if f.SecretsFrom != "" {
		doc, err := loadDoc(path)
		if err != nil {
			return nil, err
		}
		_, prev, err := findEntry(doc, f.SecretsFrom)
		if err != nil {
			return nil, err
		}
		if prev == nil {
			return nil, i18n.Errorf("cfg.notfound", f.SecretsFrom)
		}
		old = prev.SSH
	}
	switch f.AuthMode {
	case AuthPassword:
		s.Password = f.SSHPassword
		if s.Password == "" && old != nil {
			s.Password = old.Password
		}
		if s.Password == "" {
			return nil, i18n.Errorf("cfg.nopassword")
		}
	case AuthKey:
		s.KeyFile = strings.TrimSpace(f.SSHKeyFile)
		if s.KeyFile == "" {
			return nil, i18n.Errorf("cfg.nokeyfile")
		}
		s.Passphrase = f.SSHPassphrase
		if s.Passphrase == "" && !f.ClearPassphrase && old != nil {
			s.Passphrase = old.Passphrase
		}
	case "", AuthAgent:
	default:
		return nil, i18n.Errorf("cfg.badauth", f.AuthMode)
	}
	c.SSH = s
	return c, nil
}

// loadDoc reads the config file as a YAML node tree. A missing file starts
// from the template. A file that does not parse is never edited: the user has
// to fix it by hand, so that nothing they wrote is lost.
func loadDoc(path string) (*yaml.Node, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = []byte(TemplateFor(i18n.Current()))
	} else if err != nil {
		return nil, err
	}
	if _, err := Parse(data); err != nil {
		return nil, i18n.Errorf("cfg.broken", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, i18n.Errorf("cfg.broken", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		// The decoder drops the comments of a file that holds nothing else.
		doc = yaml.Node{Kind: yaml.DocumentNode, HeadComment: onlyComments(data), Content: []*yaml.Node{{}}}
	}
	if root := doc.Content[0]; root.Kind != yaml.MappingNode { // empty or null document
		*root = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: root.HeadComment}
	}
	return &doc, nil
}

// onlyComments returns the comment lines of data.
func onlyComments(data []byte) string {
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// connectionsSeq returns the "connections" sequence of doc, creating it (or
// turning an empty "connections:" into a sequence) as needed. It switches the
// sequence to block style so that new entries are written one field per line.
func connectionsSeq(doc *yaml.Node) *yaml.Node {
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "connections" {
			v := root.Content[i+1]
			if v.Kind != yaml.SequenceNode || len(v.Content) == 0 {
				// A comment behind "connections:" moves above it: the encoder drops
				// it in front of a list.
				key := root.Content[i]
				for _, c := range []string{key.LineComment, v.HeadComment, v.LineComment} {
					if c != "" {
						key.HeadComment = strings.TrimPrefix(key.HeadComment+"\n"+c, "\n")
					}
				}
				key.LineComment = ""
				*v = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", FootComment: v.FootComment}
			}
			v.Style &^= yaml.FlowStyle
			return v
		}
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "connections"}, seq)
	return seq
}

// findEntry returns the index and the raw (not normalized) values of
// connection name, or -1 and nil when there is none.
func findEntry(doc *yaml.Node, name string) (int, *Connection, error) {
	seq := connectionsSeq(doc)
	for i, item := range seq.Content {
		var c Connection
		if err := item.Decode(&c); err != nil {
			return -1, nil, i18n.Errorf("cfg.broken", err)
		}
		if strings.TrimSpace(c.Name) == name {
			return i, &c, nil
		}
	}
	return -1, nil, nil
}

// writeDoc encodes doc, checks that the result is a valid config, and replaces
// the file atomically (write a temporary file, then rename) with mode 0600.
func writeDoc(path string, doc *yaml.Node) error {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	if err := enc.Close(); err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	if _, err := Parse(buf.Bytes()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return i18n.Errorf("cfg.write", err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return i18n.Errorf("cfg.write", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return i18n.Errorf("cfg.write", err)
	}
	if err := tmp.Close(); err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return i18n.Errorf("cfg.write", err)
	}
	return nil
}
