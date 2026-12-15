package main

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
	"github.com/cornyk/beanstalkd-manager/internal/payload"
)

// The console is a dedicated connection on which the user types protocol
// commands, as in telnet. Unlike the pooled connections it keeps its state:
// the tube it uses, the tubes it watches, and the jobs it has reserved (they
// go back to the ready queue when the console is closed).

type console struct {
	conn *beanstalk.Conn

	mu       sync.Mutex // one command at a time
	cancelMu sync.Mutex
	cancel   context.CancelFunc
	reserved []uint64

	lastMu sync.Mutex
	last   ConsoleState // state after the last command, shown while one runs
	lastAt time.Time    // when last was read
}

func (c *console) close() {
	c.cancelMu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.cancelMu.Unlock()
	c.conn.Close()
}

// ReservedJob is a job reserved by the console.
type ReservedJob struct {
	ID       uint64 `json:"id"`
	Tube     string `json:"tube"`
	TimeLeft int64  `json:"timeLeft"`
}

// ConsoleState is what the console connection holds.
type ConsoleState struct {
	Open     bool          `json:"open"`
	Busy     bool          `json:"busy"` // a command (such as reserve) is still running
	Using    string        `json:"using"`
	Watching []string      `json:"watching"`
	Reserved []ReservedJob `json:"reserved"`
}

// ConsoleReply is the answer to one command.
type ConsoleReply struct {
	Reply   string          `json:"reply"`
	Data    *string         `json:"data"`    // data block (YAML, body) when it is text
	Size    int             `json:"size"`    // data block size
	Decoded *payload.Result `json:"decoded"` // job body (FOUND / RESERVED)
	Millis  int64           `json:"millis"`
	State   ConsoleState    `json:"state"`
}

// readOnlyVerbs are the commands the console runs on read-only connections.
var readOnlyVerbs = map[string]bool{
	"peek": true, "peek-ready": true, "peek-delayed": true, "peek-buried": true,
	"stats": true, "stats-job": true, "stats-tube": true,
	"list-tubes": true, "list-tube-used": true, "list-tubes-watched": true,
	"use": true, "watch": true, "ignore": true,
}

func (a *App) consoleFor(s *server) (*console, error) {
	s.consoleMu.Lock()
	defer s.consoleMu.Unlock()
	if s.console != nil && !s.console.conn.Broken() {
		return s.console, nil
	}
	ctx, cancel := a.reqCtx()
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	conn, err := s.pool.Open(ctx)
	if err == nil && s.ctx.Err() != nil { // closed meanwhile
		conn.Close()
		err = net.ErrClosed
	}
	if err != nil {
		return nil, friendly(err)
	}
	s.console = &console{conn: conn}
	return s.console, nil
}

// ConsoleState returns the state of the console of connection name, opening it.
func (a *App) ConsoleState(name string) (*ConsoleState, error) {
	s, err := a.srv(name, false)
	if err != nil {
		return nil, err
	}
	con, err := a.consoleFor(s)
	if err != nil {
		return nil, err
	}
	if !con.mu.TryLock() {
		con.lastMu.Lock()
		st := con.last
		con.lastMu.Unlock()
		st.Busy = true
		return &st, nil
	}
	defer con.mu.Unlock()
	ctx, cancel := a.reqCtx()
	defer cancel()
	st, err := con.state(ctx)
	return &st, friendly(err)
}

func (c *console) state(ctx context.Context) (st ConsoleState, err error) {
	st = ConsoleState{Open: true, Watching: []string{}, Reserved: []ReservedJob{}}
	if c.conn.Broken() {
		st.Open = false
		return st, nil
	}
	if st.Using, err = c.conn.ListTubeUsed(ctx); err != nil {
		return st, err
	}
	if st.Watching, err = c.conn.ListTubesWatched(ctx); err != nil {
		return st, err
	}
	// Reservations end when the job is deleted, released, buried or its TTR
	// runs out; keep the ones that are still reserved.
	defer func() {
		c.lastMu.Lock()
		c.last, c.lastAt = st, wallNow()
		c.lastMu.Unlock()
	}()
	kept := c.reserved[:0]
	for _, id := range c.reserved {
		js, err := c.conn.StatsJob(ctx, id)
		if errors.Is(err, beanstalk.ErrNotFound) {
			continue
		}
		if err != nil {
			return st, err
		}
		if js.State != beanstalk.StateReserved {
			continue
		}
		kept = append(kept, id)
		st.Reserved = append(st.Reserved, ReservedJob{ID: id, Tube: js.Tube, TimeLeft: js.TimeLeft})
	}
	c.reserved = kept
	return st, nil
}

// ConsoleSend runs one command line on the console of connection name. For
// put, the line is "put <pri> <delay> <ttr>" and the body comes separately
// (the byte count is added).
func (a *App) ConsoleSend(name, line, body, encoding string) (*ConsoleReply, error) {
	s, err := a.srv(name, false)
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return nil, nil
	}
	verb := fields[0]
	if s.conn.ReadOnly && !readOnlyVerbs[verb] {
		return nil, i18n.Errorf("app.consolero")
	}
	var data []byte
	if verb == "put" {
		if len(fields) != 4 && len(fields) != 5 {
			return nil, i18n.Errorf("app.consoleput")
		}
		if data, err = decodeBody(body, encoding); err != nil {
			return nil, err
		}
		line = strings.Join(fields[:4], " ") + " " + strconv.Itoa(len(data))
	}
	con, err := a.consoleFor(s)
	if err != nil {
		return nil, err
	}
	if !con.mu.TryLock() {
		return nil, i18n.Errorf("app.consolebusy")
	}
	defer con.mu.Unlock()
	defer a.touch(s) // a reserve may have waited for long

	if verb == "quit" {
		con.close()
		return &ConsoleReply{Reply: "(closed)", State: ConsoleState{Watching: []string{}, Reserved: []ReservedJob{}}}, nil
	}

	// reserve without a timeout waits until a job arrives or the user cancels.
	var ctx context.Context
	var cancel context.CancelFunc
	switch verb {
	case "reserve":
		ctx, cancel = context.WithCancel(a.ctx)
	case "reserve-with-timeout":
		secs := 0
		if len(fields) > 1 {
			secs, _ = strconv.Atoi(fields[1])
		}
		ctx, cancel = context.WithTimeout(a.ctx, time.Duration(max(secs, 0))*time.Second+requestTimeout)
	default:
		ctx, cancel = a.reqCtx()
	}
	defer cancel()
	con.cancelMu.Lock()
	con.cancel = cancel
	con.cancelMu.Unlock()

	start := time.Now()
	reply, out, err := con.conn.Raw(ctx, line, data)
	con.cancelMu.Lock()
	con.cancel = nil
	con.cancelMu.Unlock()
	if errors.Is(err, context.Canceled) {
		return nil, tr(err, "app.consolecancel")
	}
	if err != nil {
		return nil, friendly(err)
	}
	r := &ConsoleReply{Reply: reply, Millis: time.Since(start).Milliseconds(), Size: len(out)}
	rf := strings.Fields(reply)
	if len(rf) > 0 && (rf[0] == "FOUND" || rf[0] == "RESERVED" || rf[0] == "OK") {
		if utf8.Valid(out) {
			s := string(out)
			r.Data = &s
		}
		if rf[0] != "OK" {
			d := payload.Decode(out)
			r.Decoded = &d
		}
	}
	if len(rf) > 1 && rf[0] == "RESERVED" {
		if id, err := strconv.ParseUint(rf[1], 10, 64); err == nil {
			con.reserved = append(con.reserved, id)
		}
	}
	stateCtx, stateCancel := a.reqCtx()
	defer stateCancel()
	if r.State, err = con.state(stateCtx); err != nil {
		return nil, friendly(err)
	}
	return r, nil
}

// ConsoleCancel interrupts a waiting reserve. The console connection is
// closed (its reserved jobs go back to the ready queue) and reopened by the
// next command.
func (a *App) ConsoleCancel(name string) {
	a.mu.Lock()
	s := a.servers[name]
	a.mu.Unlock()
	if s == nil {
		return
	}
	s.consoleMu.Lock()
	con := s.console
	s.consoleMu.Unlock()
	if con == nil {
		return
	}
	con.cancelMu.Lock()
	if con.cancel != nil {
		con.cancel()
	}
	con.cancelMu.Unlock()
}

// ConsoleClose closes the console connection; jobs it reserved go back to
// the ready queue.
func (a *App) ConsoleClose(name string) {
	a.mu.Lock()
	s := a.servers[name]
	a.mu.Unlock()
	if s == nil {
		return
	}
	s.consoleMu.Lock()
	if s.console != nil {
		s.console.close()
		s.console = nil
	}
	s.consoleMu.Unlock()
}
