package beanstalk

import (
	"context"
	"net"
	"sync"
	"time"
)

// Dialer opens a network connection to the server (directly or through an
// SSH tunnel).
type Dialer func(ctx context.Context) (net.Conn, error)

// Pool keeps a few idle connections and hands each one to a single caller at
// a time. Callers must leave a connection as they found it: no reserved jobs
// and no extra watched tubes (the tube used for put may change).
type Pool struct {
	dial Dialer
	sem  chan struct{}

	mu     sync.Mutex
	idle   []idleConn
	closed bool
}

type idleConn struct {
	*Conn
	since time.Time
}

// A connection that was idle for checkAfter is tried with a harmless command
// before it is used: after the computer slept or the server restarted it is
// dead, and changes are not repeated when they fail half-way. A dead one is
// often silent, so the server gets checkTimeout to answer.
var (
	checkAfter   = 15 * time.Second
	checkTimeout = 5 * time.Second
)

// NewPool returns a pool with at most size connections in use at once.
func NewPool(dial Dialer, size int) *Pool {
	return &Pool{dial: dial, sem: make(chan struct{}, size)}
}

// Do runs fn with a connection. A connection that failed is closed instead
// of being reused.
func (p *Pool) Do(ctx context.Context, fn func(*Conn) error) error {
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.sem }()

	c, err := p.get(ctx)
	if err != nil {
		return err
	}
	err = fn(c)
	// A tube exists while a connection uses it: switch back so that tubes the
	// app put into (or the probe tube) disappear once they are empty.
	if !c.broken && c.used != "default" {
		if uerr := c.Use(ctx, "default"); uerr != nil {
			c.Close()
		}
	}
	p.put(c)
	return err
}

func (p *Pool) get(ctx context.Context) (*Conn, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, net.ErrClosed
	}
	if n := len(p.idle); n > 0 {
		c := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.mu.Unlock()
		// Wall clock: Go's monotonic clock stands still while the computer sleeps.
		idle := time.Now().Round(0).Sub(c.since)
		if (idle >= 0 && idle < checkAfter) || c.alive(ctx) {
			return c.Conn, nil
		}
		// The others are most likely dead too.
		p.mu.Lock()
		p.dropIdle()
	}
	p.mu.Unlock()
	nc, err := p.dial(ctx)
	if err != nil {
		return nil, err
	}
	return NewConn(nc), nil
}

// alive reports whether the server still answers on c; if not, c is closed.
func (c *Conn) alive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	_, err := c.ListTubeUsed(ctx)
	if err != nil {
		c.Close()
	}
	return err == nil
}

// dropIdle closes the idle connections. p.mu must be held.
func (p *Pool) dropIdle() {
	for _, c := range p.idle {
		c.Close()
	}
	p.idle = nil
}

func (p *Pool) put(c *Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.broken || p.closed {
		c.Close()
		// A broken connection usually means the server restarted or the
		// tunnel dropped: the idle ones are most likely dead too.
		if c.broken {
			p.dropIdle()
		}
		return
	}
	p.idle = append(p.idle, idleConn{c, time.Now().Round(0)})
}

// Open dials a connection outside the pool, for long-lived sessions such as
// the console, which keep reservations and watch lists.
func (p *Pool) Open(ctx context.Context) (*Conn, error) {
	nc, err := p.dial(ctx)
	if err != nil {
		return nil, err
	}
	return NewConn(nc), nil
}

// Close closes the idle connections; connections in use are closed when
// they are returned.
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.dropIdle()
}
