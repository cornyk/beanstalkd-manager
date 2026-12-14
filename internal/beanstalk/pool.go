package beanstalk

import (
	"context"
	"net"
	"sync"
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
	idle   []*Conn
	closed bool
}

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
		return c, nil
	}
	p.mu.Unlock()
	nc, err := p.dial(ctx)
	if err != nil {
		return nil, err
	}
	return NewConn(nc), nil
}

func (p *Pool) put(c *Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.broken || p.closed {
		c.Close()
		// A broken connection usually means the server restarted or the
		// tunnel dropped: the idle ones are most likely dead too.
		if c.broken {
			for _, ic := range p.idle {
				ic.Close()
			}
			p.idle = nil
		}
		return
	}
	p.idle = append(p.idle, c)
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
	for _, c := range p.idle {
		c.Close()
	}
	p.idle = nil
}
