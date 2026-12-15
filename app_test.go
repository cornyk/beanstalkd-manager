package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/config"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

func TestDecodeBody(t *testing.T) {
	for _, tc := range []struct{ body, enc, want string }{
		{"héllo", "text", "héllo"},
		{"aGVs\nbG8=", "base64", "hello"},
		{"68 65 6c\n6c 6f", "hex", "hello"},
		{"0x68656c6c6f", "hex", "hello"},
	} {
		got, err := decodeBody(tc.body, tc.enc)
		if err != nil || string(got) != tc.want {
			t.Errorf("decodeBody(%q, %s) = %q, %v", tc.body, tc.enc, got, err)
		}
	}
	for _, bad := range [][2]string{{"!!", "base64"}, {"6", "hex"}, {"x", "rot13"}} {
		if _, err := decodeBody(bad[0], bad[1]); err == nil {
			t.Errorf("decodeBody(%q, %s) must fail", bad[0], bad[1])
		}
	}
	if _, _, _, _, err := (JobInput{Pri: 1 << 32}).parse(); err == nil {
		t.Error("priority above 2^32-1 must be refused")
	}
}

func TestFriendlyErrors(t *testing.T) {
	i18n.Set("en")
	defer i18n.Set("zh-CN")
	err := friendly(&beanstalk.ServerError{Cmd: "reserve-job", Reply: "UNKNOWN_COMMAND"})
	if !strings.Contains(err.Error(), "1.12 or newer") {
		t.Fatalf("old server: %v", err)
	}
	if err := friendly(&beanstalk.ServerError{Cmd: "put", Reply: "OUT_OF_MEMORY"}); err.Error() != "Server error: OUT_OF_MEMORY" {
		t.Fatalf("server error: %v", err)
	}
	if err := jobError(7, beanstalk.ErrReserved); !strings.Contains(err.Error(), "Job 7 is being processed") {
		t.Fatalf("reserved: %v", err)
	}
}

func TestReadExport(t *testing.T) {
	p := filepath.Join(t.TempDir(), "jobs.jsonl")
	os.WriteFile(p, []byte(`{"tube":"a","pri":1,"ttr":60,"body":"aGk="}

{"tube":"b","state":"buried","pri":2,"ttr":5,"body":""}
`), 0o600)
	jobs, err := readExport(p, "")
	if err != nil || len(jobs) != 2 || string(jobs[0].body) != "hi" || jobs[1].State != "buried" {
		t.Fatalf("readExport = %+v, %v", jobs, err)
	}
	if jobs, _ := readExport(p, "other"); jobs[0].Tube != "other" || jobs[1].Tube != "other" {
		t.Fatal("the target tube must override the file's tubes")
	}
	i18n.Set("en")
	defer i18n.Set("zh-CN")
	for content, want := range map[string]string{
		`{"tube":"a","body":"!!"}`:              "line 1: body",
		"\n" + `{"tube":"-x","body":""}`:        "line 2: Invalid tube name",
		`{"tube":"a","state":"lost","body":""}`: "Unknown job state",
		`{"tube":"a","body":"","color":"red"}`:  "unknown field",
		"":                                      "no jobs",
	} {
		os.WriteFile(p, []byte(content), 0o600)
		if _, err := readExport(p, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", content, want, err)
		}
	}
}

// ---------- Integration tests (scripts/test.sh) ----------

type env struct {
	app  *App
	tube string
}

// newEnv writes a config with a direct connection ("direct"), a read-only one
// ("ro") and, when the SSH server is available, one through the jump host
// ("ssh"), and loads it.
func newEnv(t *testing.T) *env {
	t.Helper()
	addr := os.Getenv("BSM_TEST_BEANSTALKD")
	if addr == "" {
		t.Skip("BSM_TEST_BEANSTALKD not set; skipping integration test")
	}
	host, port, _ := strings.Cut(addr, ":")
	dir := t.TempDir()
	t.Setenv("HOME", dir) // no ~/.ssh of the machine
	t.Setenv("SSH_AUTH_SOCK", "")
	cfg := fmt.Sprintf("connections:\n  - {name: direct, host: %s, port: %s}\n  - {name: ro, host: %s, port: %s, read_only: true}\n  - {name: refused, host: %s, port: 1}\n", host, port, host, port, host)
	if s := os.Getenv("BSM_TEST_SSH"); s != "" {
		sh, _, _ := strings.Cut(s, ":")
		cfg += fmt.Sprintf("  - {name: ssh, host: %s, port: %s, ssh: {host: %s, user: %s, password: %q}}\n", host, port, sh, os.Getenv("BSM_TEST_SSH_USER"), os.Getenv("BSM_TEST_SSH_PASSWORD"))
		cfg += fmt.Sprintf("  - {name: badpw, host: %s, port: %s, ssh: {host: %s, user: %s, password: wrong}}\n", host, port, sh, os.Getenv("BSM_TEST_SSH_USER"))
		cfg += fmt.Sprintf("  - {name: badtarget, host: %s, port: 1, ssh: {host: %s, user: %s, password: %q}}\n", host, sh, os.Getenv("BSM_TEST_SSH_USER"), os.Getenv("BSM_TEST_SSH_PASSWORD"))
	}
	p := filepath.Join(dir, "config.yaml")
	os.WriteFile(p, []byte(cfg), 0o600)
	t.Setenv(config.EnvConfigPath, p)
	i18n.Set("en")
	t.Cleanup(func() { i18n.Set("zh-CN") })
	a := NewApp()
	if st := a.LoadConfig(); st.Error != "" {
		t.Fatal(st.Error)
	}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	return &env{app: a, tube: fmt.Sprintf("app-%d", time.Now().UnixNano())}
}

type result[T any] struct {
	v   T
	err error
}

func get[T any](v T, err error) result[T] { return result[T]{v, err} }

func (r result[T]) must(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.v
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) put(t *testing.T, conn string, body string, delay int64) uint64 {
	t.Helper()
	return get(e.app.PutJob(conn, JobInput{Tube: e.tube, Pri: 100, Delay: delay, TTR: 60, Body: body})).must(t).ID
}

// waitOp waits until no operation is running.
func waitOp(t *testing.T, a *App) {
	t.Helper()
	for i := 0; i < 300; i++ {
		a.opsMu.Lock()
		n := len(a.ops)
		a.opsMu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("operation did not finish")
}

func TestIntegrationJobLifecycle(t *testing.T) {
	e := newEnv(t)
	a := e.app
	res := get(a.Connect("direct")).must(t)
	if res.Overview == nil || res.Overview.Stats["version"] == "" || res.HostKey != nil {
		t.Fatalf("Connect = %+v", res)
	}

	js := `{"event":"signup","user":{"id":7}}`
	id1 := e.put(t, "direct", js, 0)
	id2 := e.put(t, "direct", "second", 0)
	id3 := e.put(t, "direct", "later", 600)
	ov := get(a.Overview("direct")).must(t)
	var ti *TubeInfo
	for i := range ov.Tubes {
		if ov.Tubes[i].Name == e.tube {
			ti = &ov.Tubes[i]
		}
	}
	if ti == nil || ti.Ready != 2 || ti.Delayed != 1 {
		t.Fatalf("tube info = %+v", ti)
	}

	page := get(a.ListJobs("direct", ListRequest{Tube: e.tube, Limit: 2})).must(t)
	if len(page.Jobs) != 2 || page.Jobs[0].ID != id3 || page.Jobs[1].ID != id2 || page.Jobs[1].Preview != "second" || page.Newest != id3 {
		t.Fatalf("page 1 = %+v", page)
	}
	page2 := get(a.ListJobs("direct", ListRequest{Tube: e.tube, Below: page.Next, Limit: 2})).must(t)
	if len(page2.Jobs) != 1 || page2.Jobs[0].ID != id1 || page2.Jobs[0].Size != len(js) {
		t.Fatalf("page 2 = %+v", page2)
	}
	if p := get(a.ListJobs("direct", ListRequest{Tube: e.tube, State: "delayed", Limit: 10})).must(t); len(p.Jobs) != 1 || p.Jobs[0].ID != id3 {
		t.Fatalf("delayed filter = %+v", p)
	}
	ro := get(a.ListJobs("ro", ListRequest{Tube: e.tube, Limit: 10})).must(t)
	if len(ro.Jobs) != 3 {
		t.Fatalf("read-only listing = %+v", ro)
	}

	d := get(a.GetJob("direct", id1)).must(t)
	if d.Stats.Tube != e.tube || *d.BodyText != js || d.Decoded.Views[0].Kind != "json" {
		t.Fatalf("GetJob = %+v", d)
	}
	if next := get(a.PeekNext("direct", e.tube, "ready")).must(t); next == nil || next.Stats.ID != id1 {
		t.Fatalf("PeekNext = %+v", next)
	}
	if next := get(a.PeekNext("direct", e.tube, "buried")).must(t); next != nil {
		t.Fatalf("PeekNext buried = %+v", next)
	}

	// Edit: new body and priority, same state.
	newID := get(a.UpdateJob("direct", id1, JobInput{Tube: e.tube, Pri: 5, TTR: 30, Body: base64.StdEncoding.EncodeToString([]byte("edited")), Encoding: "base64"})).must(t)
	if d := get(a.GetJob("direct", newID)).must(t); *d.BodyText != "edited" || d.Stats.Pri != 5 || d.Stats.TTR != 30 || d.Stats.State != "ready" {
		t.Fatalf("edited = %+v", d.Stats)
	}
	if _, err := a.GetJob("direct", id1); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Job %d does not exist", id1)) {
		t.Fatalf("old job: %v", err)
	}

	// Bury, kick, move.
	if r := get(a.BuryJobs("direct", []uint64{newID, id2, 999999999})).must(t); r.Done != 2 || len(r.Failed) != 1 || !strings.Contains(r.Failed[0].Error, "does not exist") {
		t.Fatalf("BuryJobs = %+v", r)
	}
	if n := get(a.KickTube("direct", e.tube, 1)).must(t); n != 1 {
		t.Fatalf("KickTube = %d", n)
	}
	if r := get(a.KickJobs("direct", []uint64{id2, newID})).must(t); r.Done != 1 || len(r.Failed) != 1 || !strings.Contains(r.Failed[0].Error, "is ready") {
		t.Fatalf("KickJobs = %+v", r)
	}
	other := e.tube + "-b"
	if r := get(a.MoveJobs("direct", []uint64{id3}, other)).must(t); r.Done != 1 {
		t.Fatalf("MoveJobs = %+v", r)
	}
	if p := get(a.ListJobs("direct", ListRequest{Tube: other, Limit: 10})).must(t); len(p.Jobs) != 1 || p.Jobs[0].State != "delayed" || p.Jobs[0].Preview != "later" {
		t.Fatalf("moved = %+v", p.Jobs)
	}
	if _, err := a.MoveJobs("direct", []uint64{id2}, "-bad"); err == nil || !strings.Contains(err.Error(), "Invalid tube name") {
		t.Fatalf("move to an invalid tube: %v", err)
	}

	noErr(t, a.PauseTube("direct", e.tube, 30))
	if ov := get(a.Overview("direct")).must(t); !strings.Contains(fmt.Sprint(ov.Tubes), e.tube) {
		t.Fatal("tube missing")
	}
	noErr(t, a.PauseTube("direct", e.tube, 0))

	// Read-only connections refuse every change.
	for name, err := range map[string]error{
		"put":    func() error { _, err := a.PutJob("ro", JobInput{Tube: e.tube}); return err }(),
		"delete": func() error { _, err := a.DeleteJobs("ro", []uint64{id2}); return err }(),
		"kick":   func() error { _, err := a.KickTube("ro", e.tube, 1); return err }(),
		"pause":  a.PauseTube("ro", e.tube, 1),
		"clear":  func() error { _, err := a.ClearTube("ro", e.tube, "ready"); return err }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Errorf("%s on a read-only connection: %v", name, err)
		}
	}

	if r := get(a.DeleteJobs("direct", []uint64{id2, newID, id2})).must(t); r.Done != 2 || len(r.Failed) != 1 {
		t.Fatalf("DeleteJobs = %+v", r)
	}
	get(a.DeleteJobs("direct", []uint64{page.Jobs[0].ID})).must(t)
}

func TestIntegrationClearExportImport(t *testing.T) {
	e := newEnv(t)
	a := e.app
	s := get(a.srv("direct", true)).must(t)
	// More than clearByScan jobs, so that the scanning path is used.
	for i := 0; i < clearByScan+50; i++ {
		e.put(t, "direct", fmt.Sprintf("job %d", i), 0)
	}
	buried := e.put(t, "direct", "buried one", 0)
	get(a.BuryJobs("direct", []uint64{buried})).must(t)
	e.put(t, "direct", "delayed one", 900)

	// Export everything in the tube, oldest first.
	file := filepath.Join(t.TempDir(), "out.jsonl")
	n, err := exportJobs(context.Background(), s, ExportRequest{Tube: e.tube}, file, func(int64, int64) {})
	if err != nil || n != clearByScan+52 {
		t.Fatalf("export = %d, %v", n, err)
	}
	jobs := get(readExport(file, "")).must(t)
	if string(jobs[0].body) != "job 0" || jobs[len(jobs)-2].State != "buried" || jobs[len(jobs)-1].State != "delayed" || jobs[len(jobs)-1].Delay < 800 {
		t.Fatalf("export order/state: first %+v last %+v", jobs[0].ExportedJob, jobs[len(jobs)-1].ExportedJob)
	}

	get(a.ClearTube("direct", e.tube, "ready")).must(t)
	waitOp(t, a)
	ov := get(a.Overview("direct")).must(t)
	for _, tb := range ov.Tubes {
		if tb.Name == e.tube && (tb.Ready != 0 || tb.Buried != 1 || tb.Delayed != 1) {
			t.Fatalf("after clearing ready: %+v", tb)
		}
	}
	get(a.ClearTube("direct", e.tube, "buried")).must(t)
	waitOp(t, a)
	get(a.ClearTube("direct", e.tube, "delayed")).must(t)
	waitOp(t, a)

	// Import into another tube: states and delays are restored.
	target := e.tube + "-imported"
	imp := get(readExport(file, target)).must(t)
	if n, err := importJobs(context.Background(), s, imp, func(int64, int64) {}); err != nil || n != int64(len(imp)) {
		t.Fatalf("import = %d, %v", n, err)
	}
	ov = get(a.Overview("direct")).must(t)
	for _, tb := range ov.Tubes {
		if tb.Name == e.tube && tb.Ready+tb.Buried+tb.Delayed != 0 {
			t.Fatalf("source not cleared: %+v", tb)
		}
		if tb.Name == target && (tb.Ready != clearByScan+50 || tb.Buried != 1 || tb.Delayed != 1) {
			t.Fatalf("imported: %+v", tb)
		}
	}
	for _, st := range []string{"ready", "buried", "delayed"} {
		get(a.ClearTube("direct", target, st)).must(t)
		waitOp(t, a)
	}
}

// Large jobs: a list page fetches bodies only up to its budget, the detail of
// a very large job is not offered for editing, and exports stream.
func TestIntegrationLargeJobs(t *testing.T) {
	e := newEnv(t)
	a := e.app
	body := strings.Repeat("x", 600<<10)
	for i := 0; i < 12; i++ {
		e.put(t, "direct", fmt.Sprintf("%02d%s", i, body), 0)
	}
	huge := e.put(t, "direct", strings.Repeat("y", 3<<19), 0) // 1.5 MB

	page := get(a.ListJobs("direct", ListRequest{Tube: e.tube, Limit: 20})).must(t)
	if len(page.Jobs) != 13 {
		t.Fatalf("listed %d jobs", len(page.Jobs))
	}
	fetched := 0
	for _, j := range page.Jobs {
		if j.Size >= 0 {
			fetched++
			if j.Preview == "" {
				t.Fatalf("job %d fetched without a preview", j.ID)
			}
		}
	}
	if fetched == 0 || fetched == len(page.Jobs) {
		t.Fatalf("%d of %d bodies fetched; the budget must stop part way", fetched, len(page.Jobs))
	}

	d := get(a.GetJob("direct", huge)).must(t)
	if !d.Large || d.Body != "" || d.BodyText != nil || d.Decoded.Size != 3<<19 || !d.Decoded.Views[0].Truncated {
		t.Fatalf("large detail: large=%v body=%d text=%v size=%d", d.Large, len(d.Body), d.BodyText != nil, d.Decoded.Size)
	}
	if d := get(a.GetJob("direct", page.Jobs[1].ID)).must(t); d.Large || d.BodyText == nil {
		t.Fatal("a 600 KB job is still editable")
	}

	s := get(a.srv("direct", false)).must(t)
	file := filepath.Join(t.TempDir(), "big.jsonl")
	n, err := exportJobs(context.Background(), s, ExportRequest{Tube: e.tube}, file, func(int64, int64) {})
	if err != nil || n != 13 {
		t.Fatalf("export = %d, %v", n, err)
	}
	jobs := get(readExport(file, "")).must(t)
	if len(jobs[0].body) != len(body)+2 || !strings.HasPrefix(string(jobs[0].body), "00") || len(jobs[12].body) != 3<<19 {
		t.Fatalf("exported bodies: %d, %d", len(jobs[0].body), len(jobs[12].body))
	}
	noErr(t, s.pool.Do(context.Background(), func(c *beanstalk.Conn) error {
		_, err := c.Clear(context.Background(), e.tube, "ready", 100, nil)
		return err
	}))
}

func TestIntegrationConsole(t *testing.T) {
	e := newEnv(t)
	a := e.app
	id := e.put(t, "direct", `{"a":1}`, 0)

	send := func(conn, line, body string) *ConsoleReply {
		t.Helper()
		return get(a.ConsoleSend(conn, line, body, "text")).must(t)
	}
	if r := send("direct", "watch "+e.tube, ""); r.Reply != "WATCHING 2" || len(r.State.Watching) != 2 {
		t.Fatalf("watch = %+v", r)
	}
	send("direct", "ignore default", "")
	r := send("direct", "reserve-with-timeout 1", "")
	if r.Reply != fmt.Sprintf("RESERVED %d 7", id) || *r.Data != `{"a":1}` || r.Decoded.Views[0].Kind != "json" {
		t.Fatalf("reserve = %+v", r)
	}
	if len(r.State.Reserved) != 1 || r.State.Reserved[0].ID != id || r.State.Reserved[0].TimeLeft < 50 {
		t.Fatalf("reserved state = %+v", r.State)
	}
	// While the console holds it, the app cannot change it.
	if _, err := a.UpdateJob("direct", id, JobInput{Tube: e.tube, TTR: 1}); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("update of a reserved job: %v", err)
	}
	if r := send("direct", fmt.Sprintf("release %d 0 0", id), ""); r.Reply != "RELEASED" || len(r.State.Reserved) != 0 {
		t.Fatalf("release = %+v", r)
	}
	if r := send("direct", "use "+e.tube, ""); r.State.Using != e.tube {
		t.Fatalf("use = %+v", r)
	}
	r = send("direct", "put 0 0 60", "from console")
	if !strings.HasPrefix(r.Reply, "INSERTED ") {
		t.Fatalf("put = %+v", r)
	}
	if r := send("direct", "stats-tube "+e.tube, ""); !strings.HasPrefix(r.Reply, "OK ") || !strings.Contains(*r.Data, "current-jobs-ready: 2") {
		t.Fatalf("stats-tube = %+v", r)
	}
	if _, err := a.ConsoleSend("direct", "put 0 0", "x", "text"); err == nil {
		t.Fatal("put without TTR must be refused")
	}
	if r := send("direct", "bogus", ""); r.Reply != "UNKNOWN_COMMAND" {
		t.Fatalf("bogus = %+v", r)
	}

	// A waiting reserve can be cancelled; the next command reopens the console.
	send("direct", "reserve-with-timeout 0", "") // takes one of the two ready jobs
	send("direct", "watch nothing-here-"+e.tube, "")
	send("direct", "ignore "+e.tube, "")
	done := make(chan error, 1)
	go func() { _, err := a.ConsoleSend("direct", "reserve", "", "text"); done <- err }()
	time.Sleep(300 * time.Millisecond)
	if _, err := a.ConsoleSend("direct", "stats", "", "text"); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("second command while waiting: %v", err)
	}
	// Reopening the console panel must not wait for the reserve.
	stateDone := make(chan *ConsoleState, 1)
	go func() { st, _ := a.ConsoleState("direct"); stateDone <- st }()
	select {
	case st := <-stateDone:
		if st == nil || !st.Busy || len(st.Watching) != 1 {
			t.Fatalf("state while busy = %+v", st)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ConsoleState waited for the running reserve")
	}
	a.ConsoleCancel("direct")
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Cancelled") {
			t.Fatalf("cancelled reserve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not interrupt reserve")
	}
	st := get(a.ConsoleState("direct")).must(t)
	if !st.Open || len(st.Reserved) != 0 || st.Using != "default" {
		t.Fatalf("reopened console = %+v", st)
	}
	// The job reserved by the closed console went back to the ready queue.
	if ov := get(a.Overview("direct")).must(t); !strings.Contains(fmt.Sprintf("%+v", ov.Tubes), "Name:"+e.tube+" Ready:2") {
		t.Fatalf("jobs not released: %+v", ov.Tubes)
	}

	// Read-only consoles only view.
	if _, err := a.ConsoleSend("ro", "delete "+fmt.Sprint(id), "", "text"); err == nil || !strings.Contains(err.Error(), "viewing commands") {
		t.Fatalf("delete on a read-only console: %v", err)
	}
	if r := send("ro", "peek "+fmt.Sprint(id), ""); !strings.HasPrefix(r.Reply, "FOUND") {
		t.Fatalf("peek on a read-only console = %+v", r)
	}
	a.ConsoleClose("direct")
	s := get(a.srv("direct", true)).must(t)
	noErr(t, s.pool.Do(context.Background(), func(c *beanstalk.Conn) error {
		_, err := c.Clear(context.Background(), e.tube, "ready", 100, nil)
		return err
	}))
}

func TestIntegrationConnectErrors(t *testing.T) {
	e := newEnv(t)
	a := e.app
	if _, err := a.Connect("refused"); err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("refused: %v", err)
	}
	if _, err := a.Connect("missing"); err == nil || !strings.Contains(err.Error(), "Connection not found") {
		t.Fatalf("missing: %v", err)
	}
	if os.Getenv("BSM_TEST_SSH") == "" {
		return
	}
	res := get(a.Connect("ssh")).must(t)
	if res.HostKey == nil || !strings.HasPrefix(res.HostKey.Fingerprint, "SHA256:") {
		t.Fatalf("first SSH connect must ask for the host key: %+v", res)
	}
	if err := a.TrustHostKey("ssh", "SHA256:something-else"); err == nil {
		t.Fatal("a different fingerprint must not be trusted")
	}
	res = get(a.Connect("ssh")).must(t)
	noErr(t, a.TrustHostKey("ssh", res.HostKey.Fingerprint))
	keyType := res.HostKey.KeyType
	res = get(a.Connect("ssh")).must(t)
	if res.Overview == nil {
		t.Fatalf("SSH connect after trusting = %+v", res)
	}
	// The key is stored next to the config file.
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv(config.EnvConfigPath)), "known_hosts")); err != nil || !strings.Contains(string(data), keyType) {
		t.Fatalf("known_hosts: %q, %v", data, err)
	}
	// A waiting reserve in the console can be cancelled through the tunnel,
	// although SSH channels have no deadlines.
	get(a.ConsoleSend("ssh", "watch empty-"+e.tube, "", "text")).must(t)
	get(a.ConsoleSend("ssh", "ignore default", "", "text")).must(t)
	done := make(chan error, 1)
	go func() { _, err := a.ConsoleSend("ssh", "reserve", "", "text"); done <- err }()
	time.Sleep(300 * time.Millisecond)
	a.ConsoleCancel("ssh")
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Cancelled") {
			t.Fatalf("cancelled reserve over SSH: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not interrupt reserve over SSH")
	}
	if st := get(a.ConsoleState("ssh")).must(t); !st.Open || st.Busy {
		t.Fatalf("console after cancel = %+v", st)
	}

	// Jobs put through the tunnel are visible directly.
	id := get(a.PutJob("ssh", JobInput{Tube: e.tube, TTR: 10, Body: "via ssh"})).must(t).ID
	if d := get(a.GetJob("direct", id)).must(t); *d.BodyText != "via ssh" {
		t.Fatal(d)
	}
	get(a.DeleteJobs("ssh", []uint64{id})).must(t)

	if _, err := a.Connect("badpw"); err == nil || !strings.Contains(err.Error(), "Login to jump host") {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := a.Connect("badtarget"); err == nil || !strings.Contains(err.Error(), "jump host cannot reach beanstalkd") {
		t.Fatalf("unreachable target: %v", err)
	}

	// TestConnection with the stored password (SecretsFrom), before saving.
	f := get(a.GetConnection("ssh")).must(t)
	f.SecretsFrom = "ssh"
	if r := get(a.TestConnection(*f)).must(t); r.Overview == nil {
		t.Fatalf("TestConnection = %+v", r)
	}
	f.SecretsFrom, f.SSHPassword = "", ""
	if _, err := a.TestConnection(*f); err == nil {
		t.Fatal("TestConnection without a password must fail")
	}
}

// A connection not used for idleAfter is closed, unless an operation runs on
// it, and the next request opens it again.
func TestIdleAndDisconnect(t *testing.T) {
	e := newEnv(t)
	a := e.app
	open := func() *server {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.servers["direct"]
	}
	s := get(a.srv("direct", false)).must(t)
	start := time.Now()
	a.closeIdle(start.Add(idleAfter - time.Minute))
	if open() != s {
		t.Fatal("closed too early")
	}
	release := a.hold(s)
	a.closeIdle(start.Add(2 * idleAfter))
	if err := a.Disconnect("direct"); err == nil || open() != s {
		t.Fatalf("closed during an operation: %v", err)
	}
	release()
	a.closeIdle(start.Add(2 * idleAfter))
	if open() != nil {
		t.Fatal("an idle connection must be closed")
	}
	get(a.Overview("direct")).must(t) // opens it again
	if err := a.Disconnect("direct"); err != nil || open() != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if err := a.Disconnect("direct"); err != nil {
		t.Fatalf("Disconnect twice: %v", err)
	}
}

// Closing a connection gives back the jobs its console has reserved, so it
// stays open while the console holds one or waits for one.
func TestIntegrationIdleConsole(t *testing.T) {
	e := newEnv(t)
	a := e.app
	id := e.put(t, "direct", "x", 0)
	open := func() bool {
		a.closeIdle(time.Now().Add(2 * idleAfter))
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.servers["direct"] != nil
	}
	send := func(line string) {
		t.Helper()
		get(a.ConsoleSend("direct", line, "", "text")).must(t)
	}
	send("watch " + e.tube)
	send("reserve-with-timeout 1")
	if !open() || a.ConsoleHeld("direct") != 1 {
		t.Fatalf("closed while the console holds a job (%d held)", a.ConsoleHeld("direct"))
	}
	// Once the reservation is gone (here: deleted), nothing is held any more.
	send(fmt.Sprintf("delete %d", id))
	if n := a.ConsoleHeld("direct"); n != 0 {
		t.Fatalf("%d jobs held after the delete", n)
	}
	done := make(chan error, 1)
	go func() { _, err := a.ConsoleSend("direct", "reserve", "", "text"); done <- err }()
	time.Sleep(300 * time.Millisecond)
	if !open() {
		t.Fatal("closed while the console waits for a job")
	}
	a.ConsoleCancel("direct")
	<-done
	if open() {
		t.Fatal("an idle console must not keep the connection open")
	}
}

// A jump host that accepts connections but never answers must not block
// disconnecting, reloading the config or quitting.
func TestSilentJumpHost(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	p := filepath.Join(dir, "c.yaml")
	yaml := fmt.Sprintf("connections:\n  - {name: h, host: x, ssh: {host: 127.0.0.1, port: %d, user: u, password: p}}\n", l.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvConfigPath, p)
	for what, act := range map[string]func(a *App){
		"Disconnect": func(a *App) { a.Disconnect("h") },
		"reload": func(a *App) {
			os.WriteFile(p, []byte("connections: []\n"), 0o600)
			a.LoadConfig()
			os.WriteFile(p, []byte(yaml), 0o600)
		},
		"shutdown": func(a *App) { a.shutdown(context.Background()) },
	} {
		for _, use := range []func(a *App){
			func(a *App) { a.Connect("h") },
			func(a *App) { a.ConsoleState("h") },
		} {
			a := NewApp()
			a.LoadConfig()
			ended := make(chan bool)
			go func() { use(a); close(ended) }()
			time.Sleep(200 * time.Millisecond)
			start := time.Now()
			act(a)
			<-ended
			if d := time.Since(start); d > 2*time.Second {
				t.Errorf("%s took %v", what, d)
			}
		}
	}
}

// Editing one connection must not close the others: the console gives back
// its jobs then, and running operations fail.
func TestIntegrationReloadKeepsOthers(t *testing.T) {
	e := newEnv(t)
	a := e.app
	e.put(t, "direct", "x", 0)
	for _, line := range []string{"watch " + e.tube, "reserve-with-timeout 1"} {
		get(a.ConsoleSend("direct", line, "", "text")).must(t)
	}
	st := get(a.DeleteConnection("refused")).must(t)
	if n := a.ConsoleHeld("direct"); n != 1 || !slices.Equal(st.Kept, []string{"direct"}) {
		t.Fatalf("another connection was closed: %d held, kept %v", n, st.Kept)
	}
	s := get(a.srv("direct", false)).must(t)
	release := a.hold(s)
	if _, err := a.DeleteConnection("direct"); err == nil {
		t.Fatal("deleted while an operation runs")
	}
	release()
	f := get(a.GetConnection("direct")).must(t)
	f.ReadOnly = true
	if st = get(a.SaveConnection("direct", *f)).must(t); len(st.Kept) != 0 {
		t.Fatalf("a changed connection must be closed: %v", st.Kept)
	}
	if !get(a.Overview("direct")).must(t).ReadOnly {
		t.Fatal("the change has no effect")
	}
}

// Reservations end with their TTR, without asking the server.
func TestIntegrationConsoleTTR(t *testing.T) {
	e := newEnv(t)
	a := e.app
	e.put(t, "direct", "x", 0)
	for _, line := range []string{"watch " + e.tube, "reserve-with-timeout 1"} {
		get(a.ConsoleSend("direct", line, "", "text")).must(t)
	}
	s := get(a.srv("direct", false)).must(t)
	s.console.lastMu.Lock()
	s.console.lastAt = s.console.lastAt.Add(-time.Hour)
	s.console.lastMu.Unlock()
	if n := a.ConsoleHeld("direct"); n != 0 {
		t.Fatalf("%d jobs held long after the TTR", n)
	}
}
