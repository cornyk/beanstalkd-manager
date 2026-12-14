// Package beanstalk implements the beanstalkd text protocol
// (https://github.com/beanstalkd/beanstalkd/blob/master/doc/protocol.txt).
//
// A Conn is one server connection. It is not safe for concurrent use; Pool
// hands out connections to one caller at a time. Commands can be pipelined:
// beanstalkd answers in order, so many requests can be written before the
// replies are read, which makes scanning thousands of job IDs fast even over
// a slow SSH tunnel.
package beanstalk

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Protocol replies that are not successes. They are returned as errors so
// that callers can test them with errors.Is.
var (
	ErrNotFound     = errors.New("NOT_FOUND")
	ErrTimedOut     = errors.New("TIMED_OUT")
	ErrDeadlineSoon = errors.New("DEADLINE_SOON")
	ErrNotIgnored   = errors.New("NOT_IGNORED")
	ErrJobTooBig    = errors.New("JOB_TOO_BIG")
	ErrDraining     = errors.New("DRAINING")
	ErrBadTube      = errors.New("invalid tube name")
)

// ServerError is an unexpected or error reply, such as OUT_OF_MEMORY,
// BAD_FORMAT or UNKNOWN_COMMAND.
type ServerError struct {
	Cmd   string // the command verb
	Reply string // the reply line
}

func (e *ServerError) Error() string { return fmt.Sprintf("%s: %s", e.Cmd, e.Reply) }

// MaxData bounds the data block of a reply (a job body or statistics), so
// that a broken or hostile server cannot make the app allocate without limit.
const MaxData = 256 << 20

// MaxTubeName is the longest tube name beanstalkd accepts.
const MaxTubeName = 200

var tubeName = regexp.MustCompile(`^[A-Za-z0-9+/;.$_()][A-Za-z0-9\-+/;.$_()]*$`)

// ValidTube reports whether name is a valid tube name.
func ValidTube(name string) bool {
	return len(name) <= MaxTubeName && tubeName.MatchString(name)
}

// Conn is one connection to beanstalkd.
type Conn struct {
	nc     net.Conn
	r      *bufio.Reader
	w      *bufio.Writer
	used   string // tube selected with "use" ("" means not yet known: default)
	broken bool
	// noDeadline is set for connections without deadlines, such as SSH
	// channels: they are closed instead to interrupt a command.
	noDeadline bool
}

// NewConn wraps an established network connection.
func NewConn(nc net.Conn) *Conn {
	return &Conn{
		nc: nc, r: bufio.NewReaderSize(nc, 64<<10), w: bufio.NewWriterSize(nc, 64<<10), used: "default",
		noDeadline: nc.SetDeadline(time.Time{}) != nil,
	}
}

// Close closes the connection. Jobs reserved on it go back to the ready queue.
func (c *Conn) Close() error {
	c.broken = true
	return c.nc.Close()
}

// Broken reports whether the connection failed and must not be reused.
func (c *Conn) Broken() bool { return c.broken }

// bind applies the deadline of ctx to the connection and interrupts blocked
// reads and writes when ctx is done. The returned function must be called
// when the exchange is over.
//
// SSH channels support no deadlines; there the connection is closed when ctx
// is done (the exchange is lost anyway, and a closed console connection gives
// its reserved jobs back).
func (c *Conn) bind(ctx context.Context) func() {
	if c.noDeadline {
		stop := context.AfterFunc(ctx, func() { c.nc.Close() })
		return func() { stop() }
	}
	if d, ok := ctx.Deadline(); ok {
		_ = c.nc.SetDeadline(d)
	} else {
		_ = c.nc.SetDeadline(time.Time{})
	}
	stop := context.AfterFunc(ctx, func() { _ = c.nc.SetDeadline(time.Unix(1, 0)) })
	return func() { stop() }
}

// fail closes a connection whose exchange broke off: it is out of step with
// the server. Closing also releases the jobs it reserved.
func (c *Conn) fail(ctx context.Context, err error) error {
	c.broken = true
	c.nc.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The socket deadline can fire just before the context notices it expired.
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return err
}

// send buffers one request. Lines must not contain CR or LF.
func (c *Conn) send(line string, body []byte) {
	c.w.WriteString(line)
	c.w.WriteString("\r\n")
	if body != nil {
		c.w.Write(body)
		c.w.WriteString("\r\n")
	}
}

type reply struct {
	line string
	data []byte
}

func (r reply) word(i int) string {
	f := strings.Fields(r.line)
	if i < len(f) {
		return f[i]
	}
	return ""
}

func (r reply) id(cmd string) (uint64, error) {
	id, err := strconv.ParseUint(r.word(1), 10, 64)
	if err != nil {
		return 0, &ServerError{Cmd: cmd, Reply: r.line}
	}
	return id, nil
}

// recv reads one reply, including its data block for OK, FOUND and RESERVED.
func (c *Conn) recv() (reply, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return reply{}, err
	}
	line = strings.TrimRight(line, "\r\n")
	r := reply{line: line}
	switch r.word(0) {
	case "OK", "FOUND", "RESERVED":
		f := strings.Fields(line)
		n, err := strconv.Atoi(f[len(f)-1])
		if err != nil || n < 0 || n > MaxData {
			return r, fmt.Errorf("malformed reply %q", line)
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(c.r, buf); err != nil {
			return r, err
		}
		r.data = buf[:n]
	}
	return r, nil
}

// roundTrip sends one request and reads its reply.
func (c *Conn) roundTrip(ctx context.Context, line string, body []byte) (reply, error) {
	if c.broken {
		return reply{}, net.ErrClosed
	}
	if strings.ContainsAny(line, "\r\n") {
		return reply{}, fmt.Errorf("command contains a line break")
	}
	defer c.bind(ctx)()
	c.send(line, body)
	if err := c.w.Flush(); err != nil {
		return reply{}, c.fail(ctx, err)
	}
	r, err := c.recv()
	if err != nil {
		return reply{}, c.fail(ctx, err)
	}
	return r, nil
}

// expect maps the reply to an error unless its first word is one of ok.
func expect(cmd string, r reply, ok ...string) error {
	w := r.word(0)
	for _, o := range ok {
		if w == o {
			return nil
		}
	}
	switch w {
	case "NOT_FOUND":
		return ErrNotFound
	case "TIMED_OUT":
		return ErrTimedOut
	case "DEADLINE_SOON":
		return ErrDeadlineSoon
	case "NOT_IGNORED":
		return ErrNotIgnored
	case "JOB_TOO_BIG":
		return ErrJobTooBig
	case "DRAINING":
		return ErrDraining
	}
	return &ServerError{Cmd: cmd, Reply: r.line}
}

func checkTube(name string) error {
	if !ValidTube(name) {
		return fmt.Errorf("%w: %q", ErrBadTube, name)
	}
	return nil
}

// Raw sends one command line (and body, for put) exactly as given and returns
// the reply line and data block. It is used by the console.
func (c *Conn) Raw(ctx context.Context, line string, body []byte) (string, []byte, error) {
	r, err := c.roundTrip(ctx, line, body)
	if err != nil {
		return "", nil, err
	}
	switch strings.Fields(line + " ")[0] {
	case "use":
		if r.word(0) == "USING" {
			c.used = r.word(1)
		}
	}
	return r.line, r.data, nil
}
