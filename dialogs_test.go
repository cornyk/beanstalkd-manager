package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/config"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
	"github.com/cornyk/beanstalkd-manager/internal/tunnel"
)

// Each failure of a connection has a message that says what to do about it.
func TestConnectionErrorMessages(t *testing.T) {
	inEnglish(t)
	timeout := &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"dns":      {dialError("h:1", &net.DNSError{Name: "h"}), i18n.T("net.dns", "h")},
		"refused":  {dialError("h:1", syscall.ECONNREFUSED), i18n.T("net.refused", "h:1")},
		"timeout":  {dialError("h:1", timeout), i18n.T("net.timeout", "h:1")},
		"deadline": {dialError("h:1", context.DeadlineExceeded), i18n.T("net.timeout", "h:1")},
		"other":    {dialError("h:1", errors.New("odd")), i18n.T("net.other", "h:1", "odd")},
		"key changed": {tunnelError("j:22", "t:1", "agent", "", &tunnel.HostKeyError{Host: "j", KeyType: "ed", Fingerprint: "SHA256:x", Changed: true}),
			i18n.T("ssh.changed", "j", "ed", "SHA256:x")},
		"key unknown":     {tunnelError("j:22", "t:1", "agent", "", &tunnel.HostKeyError{Host: "j"}), i18n.T("ssh.unknownkey", "j")},
		"no agent keys":   {tunnelError("j:22", "t:1", "agent", "", tunnel.ErrNoAgentKeys), i18n.T("ssh.noagent")},
		"no password":     {tunnelError("j:22", "t:1", "password", "", tunnel.ErrNoAuth), i18n.T("ssh.noauth")},
		"passphrase":      {tunnelError("j:22", "t:1", "key", "k", tunnel.ErrNeedsPassphrase), i18n.T("ssh.passphrase")},
		"key file":        {tunnelError("j:22", "t:1", "key", "k", os.ErrNotExist), i18n.T("ssh.keyfile", "k", os.ErrNotExist)},
		"login":           {tunnelError("j:22", "t:1", "key", "k", errors.New("ssh: unable to authenticate")), i18n.T("ssh.auth.key", "j:22")},
		"target":          {tunnelError("j:22", "t:1", "key", "k", &ssh.OpenChannelError{Message: "no route"}), i18n.T("ssh.target", "t:1", "no route")},
		"closed":          {tunnelError("j:22", "t:1", "key", "k", fmt.Errorf("ssh: handshake failed: %w", io.EOF)), i18n.T("ssh.closed", "j:22")},
		"handshake":       {tunnelError("j:22", "t:1", "key", "k", errors.New("ssh: handshake failed: odd")), i18n.T("ssh.jump", "j:22", "ssh: handshake failed: odd")},
		"jump":            {tunnelError("j:22", "t:1", "key", "k", errors.New("odd")), i18n.T("ssh.jump", "j:22", "odd")},
		"reserve-job":     {friendly(&beanstalk.ServerError{Cmd: "reserve-job", Reply: "UNKNOWN_COMMAND"}), i18n.T("bs.needs112")},
		"server":          {friendly(&beanstalk.ServerError{Cmd: "put", Reply: "OUT_OF_MEMORY"}), i18n.T("bs.server", "OUT_OF_MEMORY")},
		"bad tube":        {friendly(fmt.Errorf("%w: %q", beanstalk.ErrBadTube, "-x")), i18n.T("bs.badtube", "-x")},
		"too big":         {friendly(beanstalk.ErrJobTooBig), i18n.T("bs.toobig")},
		"draining":        {friendly(beanstalk.ErrDraining), i18n.T("bs.draining")},
		"timed out":       {friendly(beanstalk.ErrTimedOut), i18n.T("bs.timedout")},
		"deadline soon":   {friendly(beanstalk.ErrDeadlineSoon), i18n.T("bs.deadline")},
		"last watched":    {friendly(beanstalk.ErrNotIgnored), i18n.T("bs.lastwatch")},
		"lost":            {friendly(io.EOF), i18n.T("net.lost", io.EOF)},
		"slow":            {friendly(timeout), i18n.T("net.lost", timeout)},
		"unknown":         {friendly(errors.New("odd")), "odd"},
		"explained":       {friendly(dialError("h:1", syscall.ECONNREFUSED)), i18n.T("net.refused", "h:1")},
		"job missing":     {jobError(5, beanstalk.ErrNotFound), i18n.T("bs.notfound", uint64(5))},
		"job reserved":    {jobError(5, beanstalk.ErrReserved), i18n.T("bs.reserved", uint64(5))},
		"both jobs exist": {replaceError(5, 6, fmt.Errorf("new job: %w", io.EOF)), i18n.T("bs.partial", uint64(6), uint64(5), io.EOF)},
	} {
		if tc.err == nil || tc.err.Error() != tc.want || strings.Contains(tc.want, "%!") {
			t.Errorf("%s: got %q, want %q", name, tc.err, tc.want)
		}
	}
	for _, mode := range []string{"agent", "key", "password"} {
		if got := tunnelError("j:22", "t:1", mode, "", errors.New("unable to authenticate")).Error(); strings.HasPrefix(got, "ssh.auth.") {
			t.Errorf("no message for a failed login with %s", mode)
		}
	}
	// Cancelling is not an error to explain.
	for _, err := range []error{dialError("h", context.Canceled), tunnelError("j", "t", "key", "", context.Canceled), friendly(context.Canceled)} {
		if err != context.Canceled {
			t.Errorf("cancelled: %v", err)
		}
	}
	if friendly(nil) != nil {
		t.Error("no error must stay no error")
	}
}

// The loop started with the app closes idle connections and tells the UI.
func TestIdleLoop(t *testing.T) {
	d := fakeDesktop(t)
	writeConfig(t, "connections:\n  - {name: c, host: h}\n")
	ctx, cancel := context.WithCancel(context.Background())
	a := NewApp()
	a.ctx, a.live = ctx, true
	a.LoadConfig()
	s, err := a.open("c")
	if err != nil {
		t.Fatal(err)
	}
	s.used = s.used.Add(-idleAfter)
	ended := make(chan bool)
	go func() { a.idleLoop(ctx, 5*time.Millisecond); close(ended) }()
	for i := 0; ; i++ {
		d.mu.Lock()
		n := len(d.events)
		d.mu.Unlock()
		if n > 0 {
			break
		}
		if i == 200 {
			t.Fatal("the idle connection was not closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop does not end with the app")
	}
	if len(d.events) != 1 || d.events[0] != (event{"conn:idle", "c"}) {
		t.Fatalf("events: %v", d.events)
	}
}

func writeConfig(t *testing.T, yaml string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvConfigPath, p)
	return p
}

// wait returns the OpDone event of operation id.
func (d *desktop) wait(t *testing.T, id string) OpDone {
	t.Helper()
	if id == "" {
		t.Fatal("no operation was started")
	}
	for range 600 {
		d.mu.Lock()
		for _, e := range d.events {
			if o, ok := e.data.(OpDone); ok && e.name == "op:done" && o.ID == id {
				d.mu.Unlock()
				return o
			}
		}
		d.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s did not end", id)
	return OpDone{}
}

// Export, import, save and copy through the file dialogs, as the UI does.
func TestIntegrationDialogs(t *testing.T) {
	e := newEnv(t)
	d := fakeDesktop(t)
	a := e.app
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startup(ctx)
	defer func() { a.ctx = context.Background() }()

	id := e.put(t, "direct", "a\x00b", 0)
	file := filepath.Join(t.TempDir(), "out.jsonl")
	d.path = file
	op := get(a.ExportJobs("direct", ExportRequest{Tube: e.tube})).must(t)
	if o := d.wait(t, op); o.Error != "" || o.Done != 1 || d.offered != e.tube+".jsonl" {
		t.Fatalf("export: %+v, offered %q", o, d.offered)
	}
	// By ID, without a tube: the name falls back to "jobs".
	op = get(a.ExportJobs("ro", ExportRequest{IDs: []uint64{id, 1 << 60}})).must(t)
	if o := d.wait(t, op); o.Error != "" || o.Done != 1 || d.offered != "jobs.jsonl" {
		t.Fatalf("export by ID: %+v, offered %q", o, d.offered)
	}
	target := e.tube + "-copy"
	op = get(a.ImportJobs("direct", " "+target+" ")).must(t)
	if o := d.wait(t, op); o.Error != "" || o.Done != 1 {
		t.Fatalf("import: %+v", o)
	}
	page := get(a.ListJobs("direct", ListRequest{Tube: target, Limit: 10, Want: 10})).must(t)
	if len(page.Jobs) != 1 {
		t.Fatalf("imported %+v", page.Jobs)
	}
	if b := get(a.GetJob("direct", page.Jobs[0].ID)).must(t); b.Body != base64.StdEncoding.EncodeToString([]byte("a\x00b")) {
		t.Fatalf("imported body %q", b.Body)
	}

	d.path = filepath.Join(t.TempDir(), "body.bin")
	if p := get(a.SaveBody("direct", id)).must(t); p != d.path || d.offered != fmt.Sprintf("job-%d.bin", id) {
		t.Fatalf("SaveBody = %q, offered %q", p, d.offered)
	}
	if b, _ := os.ReadFile(d.path); string(b) != "a\x00b" {
		t.Fatalf("saved %q", b)
	}
	if err := a.CopyText("hello"); err != nil || d.clipboard != "hello" {
		t.Fatalf("CopyText: %q, %v", d.clipboard, err)
	}

	// Cancelled dialogs do nothing.
	d.path = ""
	for name, r := range map[string]result[string]{
		"export": get(a.ExportJobs("direct", ExportRequest{})), "import": get(a.ImportJobs("direct", "")), "save": get(a.SaveBody("direct", id)),
	} {
		if r.v != "" || r.err != nil {
			t.Errorf("%s cancelled: %q, %v", name, r.v, r.err)
		}
	}
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	os.WriteFile(bad, []byte("nonsense"), 0o600)
	d.path = bad
	for name, r := range map[string]result[string]{
		"broken file":        get(a.ImportJobs("direct", "")),
		"read-only":          get(a.ImportJobs("ro", "")),
		"bad tube":           get(a.ImportJobs("direct", "-x")),
		"bad state":          get(a.ExportJobs("direct", ExportRequest{State: "lost"})),
		"no connection":      get(a.ExportJobs("nope", ExportRequest{})),
		"missing job":        get(a.SaveBody("direct", 1<<60)),
		"clear bad state":    get(a.ClearTube("direct", e.tube, "reserved")),
		"clear bad tube":     get(a.ClearTube("direct", "-x", "ready")),
		"clear on read-only": get(a.ClearTube("ro", e.tube, "ready")),
	} {
		if r.err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	// A file that cannot be written ends the operation with an error.
	d.path = filepath.Join(bad, "x.jsonl")
	if o := d.wait(t, get(a.ExportJobs("direct", ExportRequest{Tube: e.tube})).must(t)); o.Error == "" {
		t.Error("export into a file that is no folder must fail")
	}
	for _, tube := range []string{e.tube, target} {
		d.wait(t, get(a.ClearTube("direct", tube, "ready")).must(t))
	}
	// Clearing an empty or missing tube is no error.
	if o := d.wait(t, get(a.ClearTube("direct", target, "buried")).must(t)); o.Error != "" || o.Done != 0 {
		t.Errorf("clear an empty tube: %+v", o)
	}
}

// A cancelled operation says so, and other IDs are ignored.
func TestCancelOp(t *testing.T) {
	d := fakeDesktop(t)
	a := NewApp()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.startup(ctx)
	s := newServer(config.Connection{}, nil, nil, 1)
	id := a.startOp(s, func(ctx context.Context, progress progressFunc) (int64, error) {
		for i := range int64(1000) {
			progress(i, 1000)
		}
		<-ctx.Done()
		return 3, ctx.Err()
	})
	a.CancelOp("other")
	a.CancelOp(id)
	if o := d.wait(t, id); !o.Canceled || o.Error != "" || o.Done != 3 {
		t.Fatalf("cancelled: %+v", o)
	}
	a.CancelOp(id) // ended: ignored
	if n := len(d.events); n > 5 {
		t.Errorf("%d progress events in an instant", n)
	}
}

// The key of a new jump host can be confirmed while testing a connection
// that is not saved yet.
func TestIntegrationTestConnectionHostKey(t *testing.T) {
	e := newEnv(t)
	a := e.app
	f := get(a.GetConnection("ssh")).must(t)
	f.SecretsFrom = "ssh"
	r := get(a.TestConnection(*f)).must(t)
	if r.HostKey == nil {
		t.Fatalf("want a host key prompt, got %+v", r)
	}
	if err := a.TrustTestHostKey("SHA256:other"); err == nil {
		t.Fatal("another fingerprint was trusted")
	}
	r = get(a.TestConnection(*f)).must(t)
	noErr(t, a.TrustTestHostKey(r.HostKey.Fingerprint))
	if r = get(a.TestConnection(*f)).must(t); r.Overview == nil {
		t.Fatalf("after trusting: %+v", r)
	}
	f.Port = "1"
	if _, err := a.TestConnection(*f); err == nil {
		t.Fatal("an unreachable server passed the test")
	}
}
