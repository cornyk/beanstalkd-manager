package main

import (
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"sync"
	"time"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/config"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
	"github.com/cornyk/beanstalkd-manager/internal/tunnel"
)

// App is bound to the frontend; its exported methods are available in
// JavaScript as window.go.main.App.<Method> and return Promises.
type App struct {
	ctx  context.Context
	live bool // running in Wails (events and dialogs work)

	mu         sync.Mutex
	configPath string
	cfg        *config.Config
	servers    map[string]*server
	// hostKeys holds the jump host keys shown to the user for confirmation,
	// by connection name.
	hostKeys map[string]*tunnel.HostKeyError

	opsMu sync.Mutex
	ops   map[string]context.CancelFunc
	opSeq int
}

// server is an open connection to one configured beanstalkd.
type server struct {
	// Guarded by App.mu, see idle.go.
	used time.Time // last use
	busy int       // running operations

	conn config.Connection
	tun  *tunnel.Tunnel // nil for direct connections
	pool *beanstalk.Pool

	ctx    context.Context // ends when the server is closed
	cancel context.CancelFunc

	consoleMu sync.Mutex
	console   *console
}

func newServer(c config.Connection, dial beanstalk.Dialer, tun *tunnel.Tunnel, size int) *server {
	s := &server{conn: c, tun: tun, pool: beanstalk.NewPool(dial, size), used: wallNow()}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// close does not wait for the network: it is called with App.mu held.
func (s *server) close() {
	s.cancel() // ends opening the console, which holds consoleMu
	s.pool.Close()
	if s.tun != nil {
		s.tun.Close()
	}
	s.consoleMu.Lock()
	if s.console != nil {
		s.console.close()
		s.console = nil
	}
	s.consoleMu.Unlock()
}

// NewApp creates the application object.
func NewApp() *App {
	return &App{ctx: context.Background(), servers: map[string]*server{}, hostKeys: map[string]*tunnel.HostKeyError{}, ops: map[string]context.CancelFunc{}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx, a.live = ctx, true
	go a.idleLoop(ctx, idleCheck)
}

func (a *App) shutdown(context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.servers {
		s.close()
	}
	a.servers = map[string]*server{}
}

// requestTimeout bounds interactive calls. Long operations (clearing a
// tube, exporting) run as cancellable operations instead.
const requestTimeout = 60 * time.Second

func (a *App) reqCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, requestTimeout)
}

// ---------- Config ----------

// ConnInfo is the frontend view of a connection. It never contains passwords.
type ConnInfo struct {
	Name     string `json:"name"`
	Addr     string `json:"addr"`
	ReadOnly bool   `json:"readOnly"`
	Via      string `json:"via"` // user@jump-host:port, empty for direct connections
}

// State is the result of loading the config file.
type State struct {
	ConfigPath  string     `json:"configPath"`
	Created     bool       `json:"created"`
	Connections []ConnInfo `json:"connections"`
	Error       string     `json:"error"`
	Kept        []string   `json:"kept"` // connections that stayed open
}

// LoadConfig locates and (re)loads the config file, creating a template on
// first start, and closes the open connections that were changed or removed.
// Errors are returned in State.Error so the UI can show them.
func (a *App) LoadConfig() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := State{Connections: []ConnInfo{}, Kept: []string{}}
	// Drop the previous config first: a broken file must not leave stale
	// connections usable behind an error message.
	a.cfg = nil
	old := a.servers
	a.servers = map[string]*server{}
	defer func() {
		for name, s := range old {
			if a.servers[name] != s {
				s.close()
			}
		}
	}()

	p, err := config.DefaultPath()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.ConfigPath = p
	a.configPath = p
	if st.Created, err = config.EnsureTemplate(p); err != nil {
		st.Error = i18n.T("cfg.templatefail", err)
		return st
	}
	cfg, err := config.Load(p)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	a.cfg = cfg
	for _, c := range cfg.Connections {
		info := ConnInfo{Name: c.Name, Addr: c.Addr(), ReadOnly: c.ReadOnly}
		if c.SSH != nil {
			info.Via = c.SSH.User + "@" + tunnel.Config{Host: c.SSH.Host, Port: c.SSH.Port}.Addr()
		}
		st.Connections = append(st.Connections, info)
		if s := old[c.Name]; s != nil && reflect.DeepEqual(s.conn, c) {
			a.servers[c.Name] = s
			st.Kept = append(st.Kept, c.Name)
		}
	}
	return st
}

// OpenConfig opens the config file in the system's text editor.
func (a *App) OpenConfig() error {
	p, err := a.path()
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch goruntime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-t", p) // -t: default text editor
	case "windows":
		cmd = exec.Command("notepad.exe", p)
	default:
		cmd = exec.Command("xdg-open", p)
	}
	return startCommand(cmd)
}

func (a *App) path() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.configPath == "" {
		return "", i18n.Errorf("cfg.pathunknown")
	}
	return a.configPath, nil
}

// knownHosts returns ~/.ssh/known_hosts (read only) and the app's own file
// next to the config file, where confirmed keys are written.
func (a *App) knownHosts() tunnel.KnownHosts {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.knownHostsLocked()
}

// knownHostsLocked is knownHosts for callers holding a.mu.
func (a *App) knownHostsLocked() tunnel.KnownHosts {
	dir := filepath.Dir(a.configPath)
	if a.configPath == "" {
		dir, _ = config.Dir()
	}
	return tunnel.DefaultKnownHosts(filepath.Join(dir, "known_hosts"))
}

// ---------- Editing connections ----------
// The app edits the same config file that can be edited by hand: only the
// changed entry is rewritten, and stored passwords never travel to the UI.

// GetConnection returns connection name as written in the config file, for
// the editor, without passwords.
func (a *App) GetConnection(name string) (*config.Form, error) {
	p, err := a.path()
	if err != nil {
		return nil, err
	}
	return config.ReadForm(p, name)
}

// SaveConnection stores f, replacing connection oldName ("" adds a new one),
// and reloads the config.
func (a *App) SaveConnection(oldName string, f config.Form) (State, error) {
	p, err := a.path()
	if err != nil {
		return State{}, err
	}
	if err := a.checkBusy(oldName); err != nil {
		return State{}, err
	}
	if err := config.SaveConnection(p, oldName, f); err != nil {
		return State{}, err
	}
	return a.LoadConfig(), nil
}

// DeleteConnection removes connection name from the config file and reloads it.
func (a *App) DeleteConnection(name string) (State, error) {
	p, err := a.path()
	if err != nil {
		return State{}, err
	}
	if err := a.checkBusy(name); err != nil {
		return State{}, err
	}
	if err := config.DeleteConnection(p, name); err != nil {
		return State{}, err
	}
	return a.LoadConfig(), nil
}

// ---------- Connecting ----------

// HostKeyPrompt asks the user to confirm a jump host's key.
type HostKeyPrompt struct {
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
}

// ConnectResult is either a host key to confirm or the server overview.
type ConnectResult struct {
	HostKey  *HostKeyPrompt `json:"hostKey"`
	Overview *Overview      `json:"overview"`
}

// dialer returns how to reach c: directly, or through its jump host.
func (a *App) dialer(c *config.Connection, kh tunnel.KnownHosts) (beanstalk.Dialer, *tunnel.Tunnel) {
	addr := c.Addr()
	if c.SSH == nil {
		return func(ctx context.Context) (net.Conn, error) {
			var d net.Dialer
			nc, err := d.DialContext(ctx, "tcp", addr)
			if err != nil {
				return nil, dialError(addr, err)
			}
			return nc, nil
		}, nil
	}
	s := c.SSH
	mode := s.Auth()
	tun := tunnel.New(tunnel.Config{Host: s.Host, Port: s.Port, User: s.User, Auth: tunnel.AuthMode(mode),
		KeyFile: s.KeyFile, Passphrase: s.Passphrase, Password: s.Password}, kh)
	jump := tunnel.Config{Host: s.Host, Port: s.Port}.Addr()
	return func(ctx context.Context) (net.Conn, error) {
		nc, err := tun.Dial(ctx, addr)
		if err != nil {
			return nil, tunnelError(jump, addr, mode, s.KeyFile, err)
		}
		return nc, nil
	}, tun
}

// open returns the server for connection name, creating it if needed.
func (a *App) open(name string) (*server, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg == nil {
		return nil, i18n.Errorf("cfg.notloaded")
	}
	if s, ok := a.servers[name]; ok {
		s.used = wallNow()
		return s, nil
	}
	c, err := a.cfg.Find(name)
	if err != nil {
		return nil, err
	}
	dial, tun := a.dialer(c, a.knownHostsLocked())
	s := newServer(*c, dial, tun, poolSize)
	a.servers[name] = s
	return s, nil
}

// poolSize bounds the connections per server: auto refresh, a job scan and
// a user action can run at the same time.
const poolSize = 4

// Connect opens connection name and returns the server overview, or the jump
// host's key when the user has to confirm it first.
func (a *App) Connect(name string) (*ConnectResult, error) {
	s, err := a.open(name)
	if err != nil {
		return nil, err
	}
	ov, err := a.overview(s)
	if err != nil {
		if hke := asHostKey(err); hke != nil && !hke.Changed {
			a.mu.Lock()
			a.hostKeys[name] = hke
			a.mu.Unlock()
			return &ConnectResult{HostKey: &HostKeyPrompt{Host: hke.Host, KeyType: hke.KeyType, Fingerprint: hke.Fingerprint}}, nil
		}
		return nil, err
	}
	return &ConnectResult{Overview: ov}, nil
}

// TrustHostKey records the jump host key shown for connection name, after
// the user compared the fingerprint.
func (a *App) TrustHostKey(name, fingerprint string) error {
	a.mu.Lock()
	hke := a.hostKeys[name]
	delete(a.hostKeys, name)
	a.mu.Unlock()
	if hke == nil || hke.Fingerprint != fingerprint {
		return i18n.Errorf("ssh.keymismatch")
	}
	return a.knownHosts().TrustHostKey(hke)
}

// TestConnection checks f without saving it. A jump host key that is not
// confirmed yet is returned as a prompt, as in Connect.
func (a *App) TestConnection(f config.Form) (*ConnectResult, error) {
	p, err := a.path()
	if err != nil {
		return nil, err
	}
	c, err := config.Resolve(p, f)
	if err != nil {
		return nil, err
	}
	dial, tun := a.dialer(c, a.knownHosts())
	s := newServer(*c, dial, tun, 1)
	defer s.close()
	ov, err := a.overview(s)
	if err != nil {
		if hke := asHostKey(err); hke != nil && !hke.Changed {
			a.mu.Lock()
			a.hostKeys["\x00test"] = hke
			a.mu.Unlock()
			return &ConnectResult{HostKey: &HostKeyPrompt{Host: hke.Host, KeyType: hke.KeyType, Fingerprint: hke.Fingerprint}}, nil
		}
		return nil, err
	}
	return &ConnectResult{Overview: ov}, nil
}

// TrustTestHostKey is TrustHostKey for the key shown by TestConnection.
func (a *App) TrustTestHostKey(fingerprint string) error {
	return a.TrustHostKey("\x00test", fingerprint)
}

// srv returns the open server for name (opening it if needed) and checks
// that changes are allowed when write is set.
func (a *App) srv(name string, write bool) (*server, error) {
	s, err := a.open(name)
	if err != nil {
		return nil, err
	}
	if write && s.conn.ReadOnly {
		return nil, i18n.Errorf("app.readonly", name)
	}
	return s, nil
}

// do runs fn on a pooled connection of server name with the request timeout.
// Read-only work is retried once on a new connection when the connection was
// lost (after a server restart or a dropped tunnel, pooled connections are
// stale); changes are never retried, as they may have been applied.
func (a *App) do(name string, write bool, fn func(ctx context.Context, c *beanstalk.Conn) error) error {
	s, err := a.srv(name, write)
	if err != nil {
		return err
	}
	ctx, cancel := a.reqCtx()
	defer cancel()
	return friendly(poolDo(ctx, s.pool, !write, func(c *beanstalk.Conn) error { return fn(ctx, c) }))
}

// poolDo runs fn on a pooled connection. With retry set (read-only work), it
// runs fn once more on a new connection when the first one broke.
func poolDo(ctx context.Context, p *beanstalk.Pool, retry bool, fn func(c *beanstalk.Conn) error) error {
	var broke bool
	run := func() error {
		return p.Do(ctx, func(c *beanstalk.Conn) error {
			err := fn(c)
			broke = c.Broken()
			return err
		})
	}
	err := run()
	if err != nil && broke && retry && ctx.Err() == nil {
		err = run()
	}
	return err
}
