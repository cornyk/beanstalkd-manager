package beanstalk

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Job is a job ID with its body.
type Job struct {
	ID   uint64
	Body []byte
}

// States of a job, as reported by stats-job.
const (
	StateReady    = "ready"
	StateDelayed  = "delayed"
	StateReserved = "reserved"
	StateBuried   = "buried"
)

// Use selects the tube that put and peek-ready/-delayed/-buried work on.
func (c *Conn) Use(ctx context.Context, tube string) error {
	if c.used == tube {
		return nil
	}
	if err := checkTube(tube); err != nil {
		return err
	}
	r, err := c.roundTrip(ctx, "use "+tube, nil)
	if err != nil {
		return err
	}
	if err := expect("use", r, "USING"); err != nil {
		return err
	}
	c.used = tube
	return nil
}

// Put inserts a job into tube. delay and ttr are in seconds. buried is true
// when the server could not grow its priority queue and buried the job.
func (c *Conn) Put(ctx context.Context, tube string, pri uint32, delay, ttr uint32, body []byte) (id uint64, buried bool, err error) {
	if err := c.Use(ctx, tube); err != nil {
		return 0, false, err
	}
	if body == nil {
		body = []byte{} // an empty body still needs its line break
	}
	r, err := c.roundTrip(ctx, fmt.Sprintf("put %d %d %d %d", pri, delay, ttr, len(body)), body)
	if err != nil {
		return 0, false, err
	}
	if err := expect("put", r, "INSERTED", "BURIED"); err != nil {
		return 0, false, err
	}
	id, err = r.id("put")
	return id, r.word(0) == "BURIED", err
}

func (c *Conn) jobReply(ctx context.Context, cmd, line string, ok string) (*Job, error) {
	r, err := c.roundTrip(ctx, line, nil)
	if err != nil {
		return nil, err
	}
	if err := expect(cmd, r, ok); err != nil {
		return nil, err
	}
	id, err := r.id(cmd)
	if err != nil {
		return nil, err
	}
	return &Job{ID: id, Body: r.data}, nil
}

// Peek returns job id.
func (c *Conn) Peek(ctx context.Context, id uint64) (*Job, error) {
	return c.jobReply(ctx, "peek", "peek "+strconv.FormatUint(id, 10), "FOUND")
}

// PeekState returns the next ready job, the delayed job with the shortest
// delay left, or the next buried job of tube. ErrNotFound means there is none.
func (c *Conn) PeekState(ctx context.Context, tube, state string) (*Job, error) {
	switch state {
	case StateReady, StateDelayed, StateBuried:
	default:
		return nil, fmt.Errorf("cannot peek %s jobs", state)
	}
	if err := c.Use(ctx, tube); err != nil {
		return nil, err
	}
	return c.jobReply(ctx, "peek-"+state, "peek-"+state, "FOUND")
}

// Reserve waits up to timeout seconds for a job from the watched tubes.
// A negative timeout waits without limit.
func (c *Conn) Reserve(ctx context.Context, timeout int) (*Job, error) {
	if timeout < 0 {
		return c.jobReply(ctx, "reserve", "reserve", "RESERVED")
	}
	return c.jobReply(ctx, "reserve-with-timeout", fmt.Sprintf("reserve-with-timeout %d", timeout), "RESERVED")
}

// ReserveJob reserves job id, whatever its tube and state (beanstalkd 1.12+).
func (c *Conn) ReserveJob(ctx context.Context, id uint64) (*Job, error) {
	return c.jobReply(ctx, "reserve-job", "reserve-job "+strconv.FormatUint(id, 10), "RESERVED")
}

func (c *Conn) simple(ctx context.Context, cmd, line string, ok ...string) (reply, error) {
	r, err := c.roundTrip(ctx, line, nil)
	if err != nil {
		return r, err
	}
	return r, expect(cmd, r, ok...)
}

// Delete removes a job that is ready, delayed, buried, or reserved by this connection.
func (c *Conn) Delete(ctx context.Context, id uint64) error {
	_, err := c.simple(ctx, "delete", "delete "+strconv.FormatUint(id, 10), "DELETED")
	return err
}

// Release puts a job reserved by this connection back into the ready queue
// (or delayed, when delay > 0).
func (c *Conn) Release(ctx context.Context, id uint64, pri, delay uint32) error {
	r, err := c.simple(ctx, "release", fmt.Sprintf("release %d %d %d", id, pri, delay), "RELEASED", "BURIED")
	if err == nil && r.word(0) == "BURIED" {
		return &ServerError{Cmd: "release", Reply: r.line}
	}
	return err
}

// Bury buries a job reserved by this connection.
func (c *Conn) Bury(ctx context.Context, id uint64, pri uint32) error {
	_, err := c.simple(ctx, "bury", fmt.Sprintf("bury %d %d", id, pri), "BURIED")
	return err
}

// Touch gives a job reserved by this connection a new TTR.
func (c *Conn) Touch(ctx context.Context, id uint64) error {
	_, err := c.simple(ctx, "touch", "touch "+strconv.FormatUint(id, 10), "TOUCHED")
	return err
}

// Watch adds tube to the watch list and returns the number of watched tubes.
func (c *Conn) Watch(ctx context.Context, tube string) (int, error) {
	if err := checkTube(tube); err != nil {
		return 0, err
	}
	r, err := c.simple(ctx, "watch", "watch "+tube, "WATCHING")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(r.word(1))
}

// Ignore removes tube from the watch list. ErrNotIgnored means it is the last one.
func (c *Conn) Ignore(ctx context.Context, tube string) (int, error) {
	if err := checkTube(tube); err != nil {
		return 0, err
	}
	r, err := c.simple(ctx, "ignore", "ignore "+tube, "WATCHING")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(r.word(1))
}

// Kick moves up to bound buried jobs of tube (or, when there are none,
// delayed jobs) into the ready queue and returns how many it moved.
func (c *Conn) Kick(ctx context.Context, tube string, bound int) (int, error) {
	if err := c.Use(ctx, tube); err != nil {
		return 0, err
	}
	r, err := c.simple(ctx, "kick", fmt.Sprintf("kick %d", bound), "KICKED")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(r.word(1))
}

// KickJob moves one buried or delayed job into the ready queue.
func (c *Conn) KickJob(ctx context.Context, id uint64) error {
	_, err := c.simple(ctx, "kick-job", "kick-job "+strconv.FormatUint(id, 10), "KICKED")
	return err
}

// PauseTube stops handing out jobs from tube for delay seconds (0 resumes it).
func (c *Conn) PauseTube(ctx context.Context, tube string, delay uint32) error {
	if err := checkTube(tube); err != nil {
		return err
	}
	_, err := c.simple(ctx, "pause-tube", fmt.Sprintf("pause-tube %s %d", tube, delay), "PAUSED")
	return err
}

func (c *Conn) yaml(ctx context.Context, cmd, line string) ([]byte, error) {
	r, err := c.simple(ctx, cmd, line, "OK")
	if err != nil {
		return nil, err
	}
	return r.data, nil
}

// Stats returns the server statistics.
func (c *Conn) Stats(ctx context.Context) (Stats, error) {
	data, err := c.yaml(ctx, "stats", "stats")
	if err != nil {
		return nil, err
	}
	return parseDict(data), nil
}

// StatsTube returns the statistics of tube.
func (c *Conn) StatsTube(ctx context.Context, tube string) (Stats, error) {
	if err := checkTube(tube); err != nil {
		return nil, err
	}
	data, err := c.yaml(ctx, "stats-tube", "stats-tube "+tube)
	if err != nil {
		return nil, err
	}
	return parseDict(data), nil
}

// StatsJob returns the statistics of job id.
func (c *Conn) StatsJob(ctx context.Context, id uint64) (*JobStats, error) {
	data, err := c.yaml(ctx, "stats-job", "stats-job "+strconv.FormatUint(id, 10))
	if err != nil {
		return nil, err
	}
	return newJobStats(parseDict(data)), nil
}

// ListTubes returns the names of all existing tubes.
func (c *Conn) ListTubes(ctx context.Context) ([]string, error) {
	data, err := c.yaml(ctx, "list-tubes", "list-tubes")
	if err != nil {
		return nil, err
	}
	return parseList(data), nil
}

// ListTubesWatched returns the tubes this connection watches.
func (c *Conn) ListTubesWatched(ctx context.Context) ([]string, error) {
	data, err := c.yaml(ctx, "list-tubes-watched", "list-tubes-watched")
	if err != nil {
		return nil, err
	}
	return parseList(data), nil
}

// ListTubeUsed returns the tube this connection uses for put.
func (c *Conn) ListTubeUsed(ctx context.Context) (string, error) {
	r, err := c.simple(ctx, "list-tube-used", "list-tube-used", "USING")
	if err != nil {
		return "", err
	}
	c.used = r.word(1)
	return c.used, nil
}

// StatsTubes returns the statistics of several tubes in one pipelined round
// trip. Tubes that disappeared in the meantime are left out.
func (c *Conn) StatsTubes(ctx context.Context, tubes []string) (map[string]Stats, error) {
	out := make(map[string]Stats, len(tubes))
	err := c.pipeline(ctx, len(tubes), func(i int) (string, error) {
		if err := checkTube(tubes[i]); err != nil {
			return "", err
		}
		return "stats-tube " + tubes[i], nil
	}, func(i int, r reply) error {
		if err := expect("stats-tube", r, "OK"); err == ErrNotFound {
			return nil
		} else if err != nil {
			return err
		}
		out[tubes[i]] = parseDict(r.data)
		return nil
	})
	return out, err
}

// StatsJobs returns the statistics of the given jobs in pipelined batches.
// Missing jobs are left out.
func (c *Conn) StatsJobs(ctx context.Context, ids []uint64) ([]*JobStats, error) {
	var out []*JobStats
	err := c.pipeline(ctx, len(ids), func(i int) (string, error) {
		return "stats-job " + strconv.FormatUint(ids[i], 10), nil
	}, func(i int, r reply) error {
		if err := expect("stats-job", r, "OK"); err == ErrNotFound {
			return nil
		} else if err != nil {
			return err
		}
		out = append(out, newJobStats(parseDict(r.data)))
		return nil
	})
	return out, err
}

// PeekMany returns the bodies of the given jobs (missing jobs are left out),
// cut to at most limit bytes each when limit > 0.
func (c *Conn) PeekMany(ctx context.Context, ids []uint64, limit int) (map[uint64][]byte, error) {
	out := make(map[uint64][]byte, len(ids))
	err := c.pipeline(ctx, len(ids), func(i int) (string, error) {
		return "peek " + strconv.FormatUint(ids[i], 10), nil
	}, func(i int, r reply) error {
		if err := expect("peek", r, "FOUND"); err == ErrNotFound {
			return nil
		} else if err != nil {
			return err
		}
		b := r.data
		if limit > 0 && len(b) > limit {
			b = b[:limit:limit]
		}
		out[ids[i]] = b
		return nil
	})
	return out, err
}

// pipelineBatch bounds the requests in flight, so that neither side's
// socket buffers fill up while the other is still writing.
const pipelineBatch = 2048

// pipeline sends n requests in batches and hands each reply to handle, in order.
func (c *Conn) pipeline(ctx context.Context, n int, line func(i int) (string, error), handle func(i int, r reply) error) error {
	return c.pipelineBodies(ctx, n, func(i int) (string, []byte, error) {
		l, err := line(i)
		return l, nil, err
	}, handle)
}

// pipelineBodies is pipeline for requests that may carry a body (put).
func (c *Conn) pipelineBodies(ctx context.Context, n int, line func(i int) (string, []byte, error), handle func(i int, r reply) error) error {
	if c.broken {
		return fmt.Errorf("connection closed")
	}
	defer c.bind(ctx)()
	for start := 0; start < n; start += pipelineBatch {
		end := min(start+pipelineBatch, n)
		for i := start; i < end; i++ {
			l, body, err := line(i)
			if err != nil {
				// Nothing of this batch has been flushed yet: drop it.
				c.w.Reset(c.nc)
				return err
			}
			c.send(l, body)
		}
		if err := c.w.Flush(); err != nil {
			return c.fail(ctx, err)
		}
		for i := start; i < end; i++ {
			r, err := c.recv()
			if err != nil {
				return c.fail(ctx, err)
			}
			if err := handle(i, r); err != nil {
				// Keep the connection in sync: read the rest of the batch.
				for j := i + 1; j < end; j++ {
					if _, err := c.recv(); err != nil {
						return c.fail(ctx, err)
					}
				}
				return err
			}
		}
	}
	return nil
}

// Stats is a statistics dictionary as sent by the server.
type Stats map[string]string

// Int returns the integer value of key, or 0.
func (s Stats) Int(key string) int64 {
	v, _ := strconv.ParseInt(s[key], 10, 64)
	return v
}

// JobStats is the result of stats-job.
type JobStats struct {
	ID       uint64 `json:"id"`
	Tube     string `json:"tube"`
	State    string `json:"state"`
	Pri      uint32 `json:"pri"`
	Age      int64  `json:"age"`
	Delay    int64  `json:"delay"`
	TTR      int64  `json:"ttr"`
	TimeLeft int64  `json:"timeLeft"`
	File     int64  `json:"file"`
	Reserves int64  `json:"reserves"`
	Timeouts int64  `json:"timeouts"`
	Releases int64  `json:"releases"`
	Buries   int64  `json:"buries"`
	Kicks    int64  `json:"kicks"`
}

func newJobStats(s Stats) *JobStats {
	id, _ := strconv.ParseUint(s["id"], 10, 64)
	pri, _ := strconv.ParseUint(s["pri"], 10, 32)
	return &JobStats{
		ID: id, Tube: s["tube"], State: s["state"], Pri: uint32(pri),
		Age: s.Int("age"), Delay: s.Int("delay"), TTR: s.Int("ttr"), TimeLeft: s.Int("time-left"),
		File: s.Int("file"), Reserves: s.Int("reserves"), Timeouts: s.Int("timeouts"),
		Releases: s.Int("releases"), Buries: s.Int("buries"), Kicks: s.Int("kicks"),
	}
}

// parseDict parses the flat YAML dictionaries beanstalkd sends ("key: value").
func parseDict(data []byte) Stats {
	out := Stats{}
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), ": ")
		if !ok || k == "---" {
			continue
		}
		out[k] = unquote(strings.TrimSpace(v))
	}
	return out
}

// parseList parses the YAML lists beanstalkd sends ("- item").
func parseList(data []byte) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "- "); ok {
			out = append(out, unquote(strings.TrimSpace(v)))
		}
	}
	return out
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		if s, err := strconv.Unquote(v); err == nil {
			return s
		}
		return v[1 : len(v)-1]
	}
	return v
}
