package beanstalk

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidTube(t *testing.T) {
	for name, want := range map[string]bool{
		"default": true, "a-b": true, "jobs.v2": true, "x+y/z;$_()": true,
		"": false, "-lead": false, "has space": false, "中文": false,
		strings.Repeat("a", 200): true, strings.Repeat("a", 201): false,
	} {
		if ValidTube(name) != want {
			t.Errorf("ValidTube(%q) = %v", name, !want)
		}
	}
}

func TestParse(t *testing.T) {
	d := parseDict([]byte("---\nid: 7\ntube: \"a b\"\nstate: buried\nversion: \"1.13\"\n"))
	if d["id"] != "7" || d["tube"] != "a b" || d["state"] != "buried" || d["version"] != "1.13" {
		t.Fatalf("parseDict = %v", d)
	}
	if l := parseList([]byte("---\n- default\n- emails\n")); strings.Join(l, ",") != "default,emails" {
		t.Fatalf("parseList = %v", l)
	}
	tubes := []string{"b", "default", "a"}
	SortTubes(tubes)
	if strings.Join(tubes, ",") != "default,a,b" {
		t.Fatal(tubes)
	}
}

// fakeServer answers each line with the replies in order and records what it got.
func fakeServer(t *testing.T, replies ...string) (*Conn, *bytes.Buffer) {
	t.Helper()
	a, b := net.Pipe()
	got := &bytes.Buffer{}
	go func() {
		defer b.Close()
		buf := make([]byte, 4096)
		for _, r := range replies {
			n, err := b.Read(buf)
			if err != nil {
				return
			}
			got.Write(buf[:n])
			b.Write([]byte(r))
		}
	}()
	t.Cleanup(func() { a.Close() })
	return NewConn(a), got
}

func TestErrorReplies(t *testing.T) {
	ctx := context.Background()
	c, _ := fakeServer(t, "NOT_FOUND\r\n", "OUT_OF_MEMORY\r\n", "FOUND 9 3\r\nabc\r\n")
	if _, err := c.Peek(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	var se *ServerError
	if err := c.Delete(ctx, 1); !errors.As(err, &se) || se.Reply != "OUT_OF_MEMORY" {
		t.Fatalf("want ServerError, got %v", err)
	}
	if j, err := c.Peek(ctx, 9); err != nil || j.ID != 9 || string(j.Body) != "abc" {
		t.Fatalf("Peek = %+v, %v", j, err)
	}
	if _, _, err := c.Raw(ctx, "stats\r\nquit", nil); err == nil {
		t.Fatal("line breaks in a command must be refused")
	}
}

// noDeadlineConn behaves like an SSH channel: deadlines are not supported.
type noDeadlineConn struct{ net.Conn }

func (noDeadlineConn) SetDeadline(time.Time) error      { return errors.New("deadline not supported") }
func (noDeadlineConn) SetReadDeadline(time.Time) error  { return errors.New("deadline not supported") }
func (noDeadlineConn) SetWriteDeadline(time.Time) error { return errors.New("deadline not supported") }

// Through an SSH tunnel, timeouts and cancellation must still interrupt a
// command that waits (e.g. reserve), although the connection has no deadlines.
func TestCancelWithoutDeadlines(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	go func() { buf := make([]byte, 100); b.Read(buf) }() // never answers
	c := NewConn(noDeadlineConn{a})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Reserve(ctx, -1)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout: Reserve = %v after %v", err, time.Since(start))
	}

	a2, b2 := net.Pipe()
	defer b2.Close()
	go func() { buf := make([]byte, 100); b2.Read(buf) }()
	c2 := NewConn(noDeadlineConn{a2})
	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel2() }()
	start = time.Now()
	if _, err := c2.Reserve(ctx2, -1); !errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
		t.Fatalf("cancel: Reserve = %v after %v", err, time.Since(start))
	}
}

func TestHugeReplyRefused(t *testing.T) {
	c, _ := fakeServer(t, "FOUND 1 99999999999\r\n")
	if _, err := c.Peek(context.Background(), 1); err == nil || !c.Broken() {
		t.Fatalf("a reply announcing 100 GB must be refused: %v", err)
	}
}

func TestCancelBreaksBlockedRead(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	go func() { buf := make([]byte, 100); b.Read(buf) }() // never answers
	c := NewConn(a)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Reserve(ctx, -1)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("Reserve = %v after %v", err, time.Since(start))
	}
	if !c.Broken() {
		t.Fatal("a connection interrupted mid-reply must not be reused")
	}
}

// Integration tests run against the server in BSM_TEST_BEANSTALKD (host:port),
// see scripts/test.sh.

var tubeSeq atomic.Int64

func server(t *testing.T) (*Pool, string) {
	t.Helper()
	addr := os.Getenv("BSM_TEST_BEANSTALKD")
	if addr == "" {
		t.Skip("BSM_TEST_BEANSTALKD not set; skipping integration test")
	}
	p := NewPool(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}, 4)
	t.Cleanup(p.Close)
	tube := fmt.Sprintf("t%d-%d", time.Now().UnixNano(), tubeSeq.Add(1))
	return p, tube
}

func do(t *testing.T, p *Pool, fn func(ctx context.Context, c *Conn) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := p.Do(ctx, func(c *Conn) error { return fn(ctx, c) }); err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, ctx context.Context, c *Conn, tube string, pri, delay uint32, body string) uint64 {
	t.Helper()
	id, _, err := c.Put(ctx, tube, pri, delay, 60, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func bury(t *testing.T, ctx context.Context, c *Conn, tube string, body string) uint64 {
	t.Helper()
	id := put(t, ctx, c, tube, 10, 0, body)
	if err := c.BuryJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIntegrationBasics(t *testing.T) {
	p, tube := server(t)
	do(t, p, func(ctx context.Context, c *Conn) error {
		body := []byte("hello\r\nworld\x00\xff") // CRLF and binary inside the body
		id, _, err := c.Put(ctx, tube, 5, 0, 30, body)
		if err != nil {
			return err
		}
		j, err := c.PeekState(ctx, tube, StateReady)
		if err != nil || j.ID != id || !bytes.Equal(j.Body, body) {
			return fmt.Errorf("peek-ready = %+v, %v", j, err)
		}
		st, err := c.StatsJob(ctx, id)
		if err != nil || st.Tube != tube || st.State != StateReady || st.Pri != 5 || st.TTR != 30 {
			return fmt.Errorf("stats-job = %+v, %v", st, err)
		}
		ts, err := c.StatsTube(ctx, tube)
		if err != nil || ts.Int("current-jobs-ready") != 1 {
			return fmt.Errorf("stats-tube = %v, %v", ts, err)
		}
		tubes, err := c.ListTubes(ctx)
		if err != nil || !strings.Contains(strings.Join(tubes, ","), tube) {
			return fmt.Errorf("list-tubes = %v, %v", tubes, err)
		}
		all, err := c.StatsTubes(ctx, []string{tube, "missing-" + tube})
		if err != nil || len(all) != 1 {
			return fmt.Errorf("StatsTubes = %v, %v", all, err)
		}
		s, err := c.Stats(ctx)
		if err != nil || s["version"] == "" {
			return fmt.Errorf("stats = %v, %v", s, err)
		}
		if err := c.PauseTube(ctx, tube, 60); err != nil {
			return err
		}
		if ts, _ := c.StatsTube(ctx, tube); ts.Int("pause") != 60 {
			return fmt.Errorf("pause not applied: %v", ts)
		}
		if err := c.PauseTube(ctx, tube, 0); err != nil {
			return err
		}
		if _, err := c.Peek(ctx, id+1_000_000); !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("peek of a missing job: %v", err)
		}
		line, data, err := c.Raw(ctx, "stats-job "+fmt.Sprint(id), nil)
		if err != nil || !strings.HasPrefix(line, "OK ") || !strings.Contains(string(data), tube) {
			return fmt.Errorf("Raw = %q %q %v", line, data, err)
		}
		return c.Delete(ctx, id)
	})
}

func TestIntegrationWatchReserve(t *testing.T) {
	p, tube := server(t)
	do(t, p, func(ctx context.Context, c *Conn) error {
		id := put(t, ctx, c, tube, 0, 0, "x")
		s, err := p.Open(ctx)
		if err != nil {
			return err
		}
		defer s.Close()
		if n, err := s.Watch(ctx, tube); err != nil || n != 2 {
			return fmt.Errorf("watch = %d, %v", n, err)
		}
		if n, err := s.Ignore(ctx, "default"); err != nil || n != 1 {
			return fmt.Errorf("ignore = %d, %v", n, err)
		}
		if _, err := s.Ignore(ctx, tube); !errors.Is(err, ErrNotIgnored) {
			return fmt.Errorf("ignoring the last tube: %v", err)
		}
		j, err := s.Reserve(ctx, 1)
		if err != nil || j.ID != id {
			return fmt.Errorf("reserve = %+v, %v", j, err)
		}
		if err := s.Touch(ctx, id); err != nil {
			return err
		}
		// Other connections cannot change a reserved job.
		if err := c.BuryJob(ctx, id); !errors.Is(err, ErrReserved) {
			return fmt.Errorf("bury of a reserved job: %v", err)
		}
		if _, err := c.Replace(ctx, id, Rewrite{}); !errors.Is(err, ErrReserved) {
			return fmt.Errorf("replace of a reserved job: %v", err)
		}
		if err := s.Release(ctx, id, 0, 0); err != nil {
			return err
		}
		if _, err := s.Reserve(ctx, 0); err != nil {
			return err
		}
		if err := s.Bury(ctx, id, 0); err != nil {
			return err
		}
		if _, err := s.Reserve(ctx, 0); !errors.Is(err, ErrTimedOut) {
			return fmt.Errorf("reserve on an empty tube: %v", err)
		}
		if n, err := c.Kick(ctx, tube, 10); err != nil || n != 1 {
			return fmt.Errorf("kick = %d, %v", n, err)
		}
		return c.Delete(ctx, id)
	})
}

func TestIntegrationScan(t *testing.T) {
	p, tube := server(t)
	other := tube + "-other"
	do(t, p, func(ctx context.Context, c *Conn) error {
		var mine []uint64
		for i := 0; i < 50; i++ {
			mine = append(mine, put(t, ctx, c, tube, 0, 0, "m"))
			put(t, ctx, c, other, 0, 0, "o")
		}
		buried := bury(t, ctx, c, tube, "b")
		newest, err := c.NewestID(ctx, []string{tube, other})
		if err != nil || newest < buried {
			return fmt.Errorf("NewestID = %d (newest job %d), %v", newest, buried, err)
		}

		inTube := func(j *JobStats) bool { return j.Tube == tube }
		r, err := c.Scan(ctx, newest+1, inTube, 20, 1<<20)
		if err != nil || len(r.Jobs) != 20 || r.Jobs[0].ID != buried || r.Jobs[1].ID != mine[49] {
			return fmt.Errorf("first page = %v, %v", r, err)
		}
		r2, err := c.Scan(ctx, r.Next, inTube, 100, 1<<20)
		if err != nil || len(r2.Jobs) != 31 || r2.Jobs[30].ID != mine[0] || r2.Next != 0 {
			return fmt.Errorf("second page: %d jobs, next %d, %v", len(r2.Jobs), r2.Next, err)
		}
		onlyBuried := func(j *JobStats) bool { return j.Tube == tube && j.State == StateBuried }
		if r, err := c.Scan(ctx, newest+1, onlyBuried, 10, 1<<20); err != nil || len(r.Jobs) != 1 || r.Jobs[0].ID != buried {
			return fmt.Errorf("buried filter = %v, %v", r, err)
		}
		// maxIDs bounds the work of one call.
		r3, err := c.Scan(ctx, newest+1, inTube, 100, 10)
		if err != nil || r3.Next != newest+1-10 {
			return fmt.Errorf("bounded scan: next %d, %v", r3.Next, err)
		}

		bodies, err := c.PeekMany(ctx, []uint64{mine[0], buried, newest + 999}, 0)
		if err != nil || len(bodies) != 2 || string(bodies[buried]) != "b" {
			return fmt.Errorf("PeekMany = %v, %v", bodies, err)
		}
		failed, err := c.DeleteMany(ctx, append(append([]uint64{}, mine...), newest+999))
		if err != nil || len(failed) != 1 {
			return fmt.Errorf("DeleteMany failed=%v, %v", failed, err)
		}
		if n, err := c.Clear(ctx, other, StateReady, 1000, nil); err != nil || n != 50 {
			return fmt.Errorf("Clear = %d, %v", n, err)
		}
		return c.Delete(ctx, buried)
	})
}

func TestIntegrationReplaceKeepsState(t *testing.T) {
	p, tube := server(t)
	target := tube + "-moved"
	do(t, p, func(ctx context.Context, c *Conn) error {
		ready := put(t, ctx, c, tube, 7, 0, "r")
		delayed := put(t, ctx, c, tube, 8, 600, "d")
		buried := bury(t, ctx, c, tube, "b")

		check := func(id uint64, state string, pri uint32, body string) error {
			st, err := c.StatsJob(ctx, id)
			if err != nil {
				return err
			}
			j, err := c.Peek(ctx, id)
			if err != nil {
				return err
			}
			if st.Tube != target || st.State != state || st.Pri != pri || string(j.Body) != body {
				return fmt.Errorf("job %d = %+v body %q", id, st, j.Body)
			}
			if state == StateDelayed && st.TimeLeft < 590 {
				return fmt.Errorf("delay not kept: %d left", st.TimeLeft)
			}
			return nil
		}
		for _, tc := range []struct {
			id    uint64
			state string
			pri   uint32
		}{{ready, StateReady, 7}, {delayed, StateDelayed, 8}, {buried, StateBuried, 10}} {
			newID, err := c.Replace(ctx, tc.id, Rewrite{Tube: &target})
			if err != nil {
				return fmt.Errorf("move %s: %w", tc.state, err)
			}
			if _, err := c.StatsJob(ctx, tc.id); !errors.Is(err, ErrNotFound) {
				return fmt.Errorf("old %s job still exists", tc.state)
			}
			if err := check(newID, tc.state, tc.pri, map[uint64]string{ready: "r", delayed: "d", buried: "b"}[tc.id]); err != nil {
				return err
			}
		}
		if ts, _ := c.StatsTube(ctx, tube); ts.Int("current-jobs-ready")+ts.Int("current-jobs-delayed")+ts.Int("current-jobs-buried") != 0 {
			return fmt.Errorf("source tube not empty: %v", ts)
		}

		// Edit the body and priority, and kick a buried job to ready on the way.
		b2 := bury(t, ctx, c, target, "old")
		pri := uint32(1)
		newID, err := c.Replace(ctx, b2, Rewrite{Body: []byte("new"), Pri: &pri, Ready: true})
		if err != nil {
			return err
		}
		if st, _ := c.StatsJob(ctx, newID); st.State != StateReady || st.Pri != 1 || st.Tube != target {
			return fmt.Errorf("edited job = %+v", st)
		}

		// A failed put (invalid tube) puts the old job back as it was.
		bad := "-bad"
		b3 := bury(t, ctx, c, target, "keep")
		if _, err := c.Replace(ctx, b3, Rewrite{Tube: &bad}); err == nil {
			return fmt.Errorf("replace into an invalid tube must fail")
		}
		if st, err := c.StatsJob(ctx, b3); err != nil || st.State != StateBuried {
			return fmt.Errorf("job not restored: %+v, %v", st, err)
		}

		if failed, err := c.KickMany(ctx, []uint64{b3, 999_999_999}); err != nil || len(failed) != 1 {
			return fmt.Errorf("KickMany failed=%v, %v", failed, err)
		}
		if st, _ := c.StatsJob(ctx, b3); st.State != StateReady {
			return fmt.Errorf("kicked job = %+v", st)
		}
		_, err = c.Clear(ctx, target, StateReady, 100, nil)
		if err == nil {
			_, err = c.Clear(ctx, target, StateDelayed, 100, nil)
		}
		if err == nil {
			_, err = c.Clear(ctx, target, StateBuried, 100, nil)
		}
		return err
	})
}

// NewestID writes nothing. It finds jobs that peek cannot see (reserved
// ones) by scanning upwards, and IDs of deleted jobs through total-jobs.
func TestIntegrationNewestID(t *testing.T) {
	p, tube := server(t)
	do(t, p, func(ctx context.Context, c *Conn) error {
		before, err := c.ListTubes(ctx)
		if err != nil {
			return err
		}
		ready := put(t, ctx, c, tube, 0, 0, "ready")
		reservedID := put(t, ctx, c, tube, 0, 0, "reserved")
		w, err := p.Open(ctx)
		if err != nil {
			return err
		}
		defer w.Close()
		if _, err := w.ReserveJob(ctx, reservedID); err != nil {
			return err
		}
		// Other test packages put jobs on the same server meanwhile, so the
		// newest job may be even newer.
		if n, err := c.NewestID(ctx, []string{tube}); err != nil || n < reservedID {
			return fmt.Errorf("NewestID with a reserved newest job = %d, want %d (%v)", n, reservedID, err)
		}
		// Nothing was written: no job in another tube, no new tube.
		after, err := c.ListTubes(ctx)
		if err != nil {
			return err
		}
		for _, name := range after {
			if !slices.Contains(before, name) && name != tube && !strings.HasPrefix(name, "t") && !strings.HasPrefix(name, "app-") {
				return fmt.Errorf("NewestID created tube %q", name)
			}
		}
		if ts, err := c.StatsTube(ctx, tube); err != nil || ts.Int("total-jobs") != 2 {
			return fmt.Errorf("stats-tube = %v, %v", ts, err)
		}
		// With every job gone, total-jobs still gives the newest ID handed out
		// (this server has no binlog).
		w.Close()
		if err := c.Delete(ctx, ready); err != nil {
			return err
		}
		if err := c.Delete(ctx, reservedID); err != nil {
			return err
		}
		if n, err := c.NewestID(ctx, []string{tube}); err != nil || n < reservedID {
			return fmt.Errorf("NewestID with no jobs = %d, want at least %d (%v)", n, reservedID, err)
		}
		return nil
	})
}

// fakeIDServer answers stats (total-jobs) and stats-job for the IDs that
// exist, on a real TCP socket (pipelining needs buffering), and counts the
// stats-job requests.
func fakeIDServer(t *testing.T, totalJobs uint64, exists func(uint64) bool) (*Conn, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var asked atomic.Int64
	go func() {
		sc, err := ln.Accept()
		if err != nil {
			return
		}
		defer sc.Close()
		r, w := bufio.NewReader(sc), bufio.NewWriter(sc)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			f := strings.Fields(line)
			switch {
			case len(f) == 1 && f[0] == "stats":
				body := fmt.Sprintf("---\ntotal-jobs: %d\n", totalJobs)
				fmt.Fprintf(w, "OK %d\r\n%s\r\n", len(body), body)
			case len(f) == 2 && f[0] == "stats-job":
				asked.Add(1)
				id, _ := strconv.ParseUint(f[1], 10, 64)
				if exists(id) {
					body := fmt.Sprintf("---\nid: %d\ntube: t\nstate: ready\n", id)
					fmt.Fprintf(w, "OK %d\r\n%s\r\n", len(body), body)
				} else {
					w.WriteString("NOT_FOUND\r\n")
				}
			default:
				w.WriteString("UNKNOWN_COMMAND\r\n")
			}
			if r.Buffered() == 0 {
				w.Flush()
			}
		}
	}()
	nc, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	return NewConn(nc), &asked
}

// After a restart with a binlog, total-jobs is small and peek sees only the
// oldest jobs of a large backlog. NewestID must still find the newest job
// without asking about every ID in between.
func TestNewestIDLargeBacklog(t *testing.T) {
	ctx := context.Background()
	const newest = 2_000_000
	c, asked := fakeIDServer(t, 1, func(id uint64) bool { return id >= 1 && id <= newest })
	n, err := c.NewestID(ctx, nil)
	if err != nil || n != newest {
		t.Fatalf("NewestID = %d, %v; want %d", n, err, newest)
	}
	if asked.Load() > 20_000 {
		t.Fatalf("asked about %d IDs", asked.Load())
	}

	// A gap of fewer than ProbeGap missing IDs is crossed.
	c2, _ := fakeIDServer(t, 1, func(id uint64) bool { return id <= 1000 || (id >= 1000+ProbeGap-1 && id <= 1000+ProbeGap+10) })
	if n, err := c2.NewestID(ctx, nil); err != nil || n != 1000+ProbeGap+10 {
		t.Fatalf("NewestID across a gap = %d, %v", n, err)
	}
}

// Connections go back to the pool using "default", so that empty tubes the
// app used (such as the probe tube) disappear.
func TestIntegrationPoolResetsUsedTube(t *testing.T) {
	p, tube := server(t)
	do(t, p, func(ctx context.Context, c *Conn) error {
		id := put(t, ctx, c, tube, 0, 0, "x")
		return c.Delete(ctx, id)
	})
	do(t, p, func(ctx context.Context, c *Conn) error {
		tubes, err := c.ListTubes(ctx)
		if err != nil {
			return err
		}
		for _, name := range tubes {
			if name == tube {
				return fmt.Errorf("tube %s still listed: %v", name, tubes)
			}
		}
		return nil
	})
}

// After a server restart or a dropped tunnel all pooled connections are dead:
// one failure must clear them, so that the next call dials afresh.
func TestIntegrationPoolDropsStaleConns(t *testing.T) {
	p, _ := server(t)
	ctx := context.Background()
	// Put two connections into the pool.
	hold := make(chan struct{})
	var wg sync.WaitGroup
	conns := make(chan *Conn, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go p.Do(ctx, func(c *Conn) error { defer wg.Done(); conns <- c; <-hold; return nil })
	}
	a, b := <-conns, <-conns
	close(hold)
	wg.Wait()
	time.Sleep(50 * time.Millisecond)
	a.nc.Close() // the server side went away (without the pool noticing)
	b.nc.Close()
	failures := 0
	for i := 0; i < 3; i++ {
		if err := p.Do(ctx, func(c *Conn) error { _, err := c.Stats(ctx); return err }); err != nil {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("%d failures with two stale connections; want exactly 1", failures)
	}
}

// MoveMany and BuryMany do what Replace and BuryJob do, for many jobs at once.
func TestIntegrationMoveManyAndBuryMany(t *testing.T) {
	p, tube := server(t)
	target := tube + "-moved"
	do(t, p, func(ctx context.Context, c *Conn) error {
		ready := put(t, ctx, c, tube, 7, 0, "r")
		delayed := put(t, ctx, c, tube, 8, 600, "d")
		buried := bury(t, ctx, c, tube, "b")
		empty := put(t, ctx, c, tube, 9, 0, "")
		held := put(t, ctx, c, tube, 1, 0, "held")
		w, err := p.Open(ctx)
		if err != nil {
			return err
		}
		defer w.Close()
		if _, err := w.ReserveJob(ctx, held); err != nil {
			return err
		}
		missing := uint64(999_999_999)

		newIDs, failed, err := c.MoveMany(ctx, []uint64{ready, delayed, buried, empty, held, missing}, target)
		if err != nil {
			return err
		}
		if len(newIDs) != 4 || !errors.Is(failed[held], ErrReserved) || !errors.Is(failed[missing], ErrNotFound) || len(failed) != 2 {
			return fmt.Errorf("MoveMany: new %v, failed %v", newIDs, failed)
		}
		want := map[uint64]struct {
			state string
			pri   uint32
			body  string
		}{ready: {StateReady, 7, "r"}, delayed: {StateDelayed, 8, "d"}, buried: {StateBuried, 10, "b"}, empty: {StateReady, 9, ""}}
		for old, w := range want {
			if _, err := c.StatsJob(ctx, old); !errors.Is(err, ErrNotFound) {
				return fmt.Errorf("old job %d still exists", old)
			}
			st, err := c.StatsJob(ctx, newIDs[old])
			if err != nil {
				return err
			}
			j, err := c.Peek(ctx, newIDs[old])
			if err != nil {
				return err
			}
			if st.Tube != target || st.State != w.state || st.Pri != w.pri || string(j.Body) != w.body {
				return fmt.Errorf("moved %d: %+v %q", old, st, j.Body)
			}
			if w.state == StateDelayed && st.TimeLeft < 590 {
				return fmt.Errorf("delay not kept: %d", st.TimeLeft)
			}
		}
		if st, _ := c.StatsJob(ctx, held); st == nil || st.Tube != tube || st.State != StateReserved {
			return fmt.Errorf("a reserved job must stay untouched: %+v", st)
		}
		w.Close()

		// BuryMany: ready and delayed get buried, buried stays, missing fails.
		r2 := put(t, ctx, c, target, 3, 0, "r2")
		d2 := put(t, ctx, c, target, 4, 300, "d2")
		failed, err = c.BuryMany(ctx, []uint64{r2, d2, newIDs[buried], missing})
		if err != nil || len(failed) != 1 || !errors.Is(failed[missing], ErrNotFound) {
			return fmt.Errorf("BuryMany: %v, %v", failed, err)
		}
		for _, id := range []uint64{r2, d2, newIDs[buried]} {
			if st, _ := c.StatsJob(ctx, id); st == nil || st.State != StateBuried {
				return fmt.Errorf("job %d not buried: %+v", id, st)
			}
		}
		for _, tb := range []string{tube, target} {
			for _, st := range []string{StateReady, StateDelayed, StateBuried} {
				if _, err := c.Clear(ctx, tb, st, 100, nil); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func TestIntegrationPoolDropsBrokenConns(t *testing.T) {
	p, _ := server(t)
	ctx := context.Background()
	var first *Conn
	p.Do(ctx, func(c *Conn) error { first = c; c.nc.Close(); c.broken = true; return nil })
	if err := p.Do(ctx, func(c *Conn) error {
		if c == first {
			return fmt.Errorf("broken connection reused")
		}
		_, err := c.Stats(ctx)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
