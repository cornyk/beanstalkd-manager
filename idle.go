package main

import (
	"context"
	"time"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// Connections stay open when the user switches to another one, so that
// switching back is quick. One that was not used for idleAfter is closed;
// the next request opens it again.

const (
	idleAfter = 30 * time.Minute
	idleCheck = time.Minute
)

// wallNow is the time without Go's monotonic clock, which stands still while
// the computer sleeps: that time counts as idle too.
func wallNow() time.Time { return time.Now().Round(0) }

// hold marks s as in use until the returned function is called: long
// operations may take longer than idleAfter between two requests.
func (a *App) hold(s *server) func() {
	a.mu.Lock()
	s.busy++
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		s.busy--
		s.used = wallNow()
		a.mu.Unlock()
	}
}

// touch marks s as used now.
func (a *App) touch(s *server) {
	a.mu.Lock()
	s.used = wallNow()
	a.mu.Unlock()
}

// Disconnect closes the connections to name (the console too). It is refused while
// an operation uses them.
func (a *App) Disconnect(name string) error {
	a.mu.Lock()
	s := a.servers[name]
	if s != nil && s.busy > 0 {
		a.mu.Unlock()
		return i18n.Errorf("app.connbusy")
	}
	delete(a.servers, name)
	a.mu.Unlock()
	if s != nil {
		s.close()
	}
	return nil
}

// checkBusy returns an error while an operation uses connection name, so that
// changing or deleting the connection does not break it.
func (a *App) checkBusy(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.servers[name]; s != nil && s.busy > 0 {
		return i18n.Errorf("app.connbusy")
	}
	return nil
}

// idleLoop looks for idle connections every interval until the app exits.
func (a *App) idleLoop(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			a.closeIdle(now.Round(0))
		}
	}
}

// closeIdle closes the connections not used since idleAfter before now and
// tells the UI.
func (a *App) closeIdle(now time.Time) {
	idle := func(s *server) bool { return s.busy == 0 && now.Sub(s.used) >= idleAfter }
	a.mu.Lock()
	found := map[string]*server{}
	for name, s := range a.servers {
		if idle(s) {
			found[name] = s
		}
	}
	a.mu.Unlock()
	for name, s := range found {
		if a.consoleHolds(s) {
			continue
		}
		// It may have been used, closed or replaced meanwhile.
		a.mu.Lock()
		ok := a.servers[name] == s && idle(s)
		if ok {
			delete(a.servers, name)
		}
		a.mu.Unlock()
		if ok {
			s.close()
			a.emit("conn:idle", name)
		}
	}
}

// consoleHolds reports whether closing the console of s would interrupt a
// waiting command or give back jobs it has reserved.
func (a *App) consoleHolds(s *server) bool {
	held, busy := a.consoleJobs(s)
	return busy || held > 0
}

// consoleJobs returns how many jobs the console of s holds, and whether a
// command is still running on it (the count is then the one before it). It
// does not ask the server, which may not answer any more: reservations end by
// themselves when the TTR runs out.
func (a *App) consoleJobs(s *server) (held int, busy bool) {
	if !s.consoleMu.TryLock() {
		return 0, true // being opened
	}
	con := s.console
	s.consoleMu.Unlock()
	if con == nil {
		return 0, false
	}
	if con.mu.TryLock() {
		broken := con.conn.Broken()
		con.mu.Unlock()
		if broken {
			return 0, false
		}
	} else {
		busy = true
	}
	con.lastMu.Lock()
	defer con.lastMu.Unlock()
	since := int64(wallNow().Sub(con.lastAt) / time.Second)
	for _, j := range con.last.Reserved {
		if j.TimeLeft >= since {
			held++
		}
	}
	return held, busy
}

// ConsoleHeld returns how many jobs the console of connection name holds:
// they go back to the ready queue when it is closed, so the UI asks first.
func (a *App) ConsoleHeld(name string) int {
	a.mu.Lock()
	s := a.servers[name]
	a.mu.Unlock()
	if s == nil {
		return 0
	}
	held, _ := a.consoleJobs(s)
	return held
}
