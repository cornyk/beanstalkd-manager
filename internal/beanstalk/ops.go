package beanstalk

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The protocol has no command that lists jobs, and none that tells the
// newest job ID. Jobs are found by their IDs, which the server hands out in
// increasing order (and keeps increasing across restarts when the binlog is
// enabled), so listing means scanning IDs downwards from the newest one.

// ErrReserved is returned for jobs that a worker has reserved: other
// connections cannot change them.
var ErrReserved = errors.New("job is reserved by a worker")

// ProbeGap is how many consecutive missing IDs NewestID accepts before it
// assumes there are no newer jobs.
const ProbeGap = 4096

// NewestID estimates the newest job ID without changing anything on the
// server. It starts at the larger of
//   - total-jobs from stats: jobs created since the server started, which is
//     the newest ID when there is no binlog and a lower bound when there is;
//   - the newest job the peek commands can see in tubes,
//
// and looks upwards until ProbeGap IDs in a row are missing (jumping ahead
// quickly through dense ranges). Jobs created after such a gap are missed.
func (c *Conn) NewestID(ctx context.Context, tubes []string) (uint64, error) {
	st, err := c.Stats(ctx)
	if err != nil {
		return 0, err
	}
	newest := uint64(max(st.Int("total-jobs"), 0))
	fronts, err := c.PeekFronts(ctx, tubes)
	if err != nil {
		return 0, err
	}
	for _, id := range fronts {
		newest = max(newest, id)
	}
	// A large backlog makes the start far too low (peek returns the oldest
	// jobs): jump ahead in doubling steps while a small window of IDs there
	// still holds jobs, then halve the step back down, and finish with a
	// full look at the IDs right after the newest one found.
	step := uint64(ProbeGap)
	for {
		top, err := c.newestIn(ctx, newest+step, probeWindow)
		if err != nil {
			return 0, err
		}
		if top == 0 {
			break
		}
		newest, step = top, step*2
	}
	for step /= 2; step >= ProbeGap; step /= 2 {
		top, err := c.newestIn(ctx, newest+step, probeWindow)
		if err != nil {
			return 0, err
		}
		newest = max(newest, top)
	}
	for {
		top, err := c.newestIn(ctx, newest+1, ProbeGap)
		if err != nil {
			return 0, err
		}
		if top == 0 {
			return newest, nil
		}
		newest = top
	}
}

// PeekFronts returns the IDs of the next ready, delayed and buried job of
// every tube, in one pipelined round trip ("use" plus three peeks per tube).
func (c *Conn) PeekFronts(ctx context.Context, tubes []string) ([]uint64, error) {
	var lines []string
	for _, t := range tubes {
		if err := checkTube(t); err != nil {
			return nil, err
		}
		lines = append(lines, "use "+t, "peek-ready", "peek-delayed", "peek-buried")
	}
	var ids []uint64
	err := c.pipeline(ctx, len(lines), func(i int) (string, error) { return lines[i], nil },
		func(i int, r reply) error {
			if strings.HasPrefix(lines[i], "use ") {
				if err := expect("use", r, "USING"); err != nil {
					return err
				}
				c.used = r.word(1)
				return nil
			}
			if err := expect(lines[i], r, "FOUND"); err == ErrNotFound {
				return nil
			} else if err != nil {
				return err
			}
			id, err := r.id(lines[i])
			if err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		})
	return ids, err
}

// probeWindow is how many IDs NewestID looks at when it jumps ahead.
const probeWindow = 64

// newestIn returns the newest existing job among the n IDs from first, or 0.
func (c *Conn) newestIn(ctx context.Context, first uint64, n int) (uint64, error) {
	ids := make([]uint64, n)
	for i := range ids {
		ids[i] = first + uint64(i)
	}
	found, err := c.StatsJobs(ctx, ids)
	if err != nil {
		return 0, err
	}
	var top uint64
	for _, j := range found {
		top = max(top, j.ID)
	}
	return top, nil
}

// ScanResult is one page of a job scan.
type ScanResult struct {
	Jobs []*JobStats // newest first
	Next uint64      // continue the scan below this ID; 0 when the scan reached ID 1
}

// scanChunk is how many IDs one pipelined step of Scan asks about.
const scanChunk = 2048

// Scan looks at the IDs below `below` in decreasing order and returns the
// jobs that match, until it has `limit` of them or has looked at maxIDs IDs.
func (c *Conn) Scan(ctx context.Context, below uint64, match func(*JobStats) bool, limit int, maxIDs uint64) (*ScanResult, error) {
	res := &ScanResult{Next: below}
	var looked uint64
	for res.Next > 1 && len(res.Jobs) < limit && looked < maxIDs {
		n := min(uint64(scanChunk), res.Next-1, maxIDs-looked)
		ids := make([]uint64, n)
		for i := range ids {
			ids[i] = res.Next - 1 - uint64(i)
		}
		found, err := c.StatsJobs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, j := range found {
			if !match(j) {
				continue
			}
			res.Jobs = append(res.Jobs, j)
			if len(res.Jobs) == limit {
				// Resume right below the last returned job.
				res.Next = j.ID
				return res, nil
			}
		}
		res.Next -= n
		looked += n
	}
	if res.Next <= 1 {
		res.Next = 0
	}
	return res, nil
}

// DeleteMany deletes the given jobs (pipelined) and returns the IDs that
// could not be deleted because they no longer exist or are reserved.
func (c *Conn) DeleteMany(ctx context.Context, ids []uint64) (failed []uint64, err error) {
	err = c.pipeline(ctx, len(ids), func(i int) (string, error) {
		return "delete " + strconv.FormatUint(ids[i], 10), nil
	}, func(i int, r reply) error {
		if err := expect("delete", r, "DELETED"); err == ErrNotFound {
			failed = append(failed, ids[i])
		} else if err != nil {
			return err
		}
		return nil
	})
	return failed, err
}

// KickMany moves the given buried or delayed jobs to the ready queue and
// returns the IDs that could not be kicked.
func (c *Conn) KickMany(ctx context.Context, ids []uint64) (failed []uint64, err error) {
	err = c.pipeline(ctx, len(ids), func(i int) (string, error) {
		return "kick-job " + strconv.FormatUint(ids[i], 10), nil
	}, func(i int, r reply) error {
		if err := expect("kick-job", r, "KICKED"); err == ErrNotFound {
			failed = append(failed, ids[i])
		} else if err != nil {
			return err
		}
		return nil
	})
	return failed, err
}

// Clear deletes the jobs of tube in state (ready, delayed or buried), one
// peek and delete at a time, until there are none left or max jobs are
// deleted. progress is called after each deletion.
func (c *Conn) Clear(ctx context.Context, tube, state string, max int, progress func(deleted int)) (int, error) {
	n := 0
	for n < max {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		j, err := c.PeekState(ctx, tube, state)
		if errors.Is(err, ErrNotFound) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		if err := c.Delete(ctx, j.ID); err != nil && !errors.Is(err, ErrNotFound) {
			return n, err
		}
		n++
		if progress != nil {
			progress(n)
		}
	}
	return n, nil
}

// Rewrite describes the new version of a job for Replace. Nil fields keep
// the old value.
type Rewrite struct {
	Tube  *string
	Pri   *uint32
	Delay *uint32 // for jobs that end up delayed; default: the time left
	TTR   *uint32
	Body  []byte
	// Ready puts the new job into the ready queue whatever the old state was.
	Ready bool
}

// Replace replaces job id with a new job (in another tube, with another body
// or other parameters) and keeps its state: a buried job stays buried and a
// delayed job keeps the delay it has left. The old job is reserved while
// this happens, so no worker can take it, and it is put back as it was when
// anything fails. Reserved jobs are refused. It returns the new job's ID.
//
// The protocol has no transaction: if the connection breaks between creating
// the new job and deleting the old one, both exist.
func (c *Conn) Replace(ctx context.Context, id uint64, rw Rewrite) (uint64, error) {
	st, err := c.StatsJob(ctx, id)
	if err != nil {
		return 0, err
	}
	if st.State == StateReserved {
		return 0, ErrReserved
	}
	old, err := c.ReserveJob(ctx, id)
	if err != nil {
		return 0, err
	}
	restore := func() {
		switch st.State {
		case StateBuried:
			_ = c.Bury(ctx, id, st.Pri)
		case StateDelayed:
			_ = c.Release(ctx, id, st.Pri, uint32(max(st.TimeLeft, 0)))
		default:
			_ = c.Release(ctx, id, st.Pri, 0)
		}
	}

	tube, pri, ttr, body := st.Tube, st.Pri, uint32(st.TTR), old.Body
	if rw.Tube != nil {
		tube = *rw.Tube
	}
	if rw.Pri != nil {
		pri = *rw.Pri
	}
	if rw.TTR != nil {
		ttr = *rw.TTR
	}
	if rw.Body != nil {
		body = rw.Body
	}
	state := st.State
	if rw.Ready {
		state = StateReady
	}
	var delay uint32
	switch state {
	case StateDelayed:
		delay = uint32(max(st.TimeLeft, 1))
		if rw.Delay != nil {
			delay = *rw.Delay
		}
	case StateBuried:
		// Insert it delayed so that no worker can reserve it before it is buried.
		delay = 3600
	}

	newID, buried, err := c.Put(ctx, tube, pri, delay, ttr, body)
	if err != nil {
		restore()
		return 0, err
	}
	if state == StateBuried && !buried {
		if _, err := c.ReserveJob(ctx, newID); err != nil {
			_ = c.Delete(ctx, newID)
			restore()
			return 0, err
		}
		if err := c.Bury(ctx, newID, pri); err != nil {
			_ = c.Delete(ctx, newID)
			restore()
			return 0, err
		}
	}
	if err := c.Delete(ctx, id); err != nil {
		return newID, fmt.Errorf("new job %d created, but deleting job %d failed: %w", newID, id, err)
	}
	return newID, nil
}

// BuryMany buries the given ready or delayed jobs in three pipelined round
// trips (reserve-job, bury, and release for the ones bury refused). Jobs
// already buried count as done. It returns the error of each job that failed.
func (c *Conn) BuryMany(ctx context.Context, ids []uint64) (map[uint64]error, error) {
	failed := map[uint64]error{}
	stats, err := c.statsByID(ctx, ids, failed)
	if err != nil {
		return nil, err
	}
	var todo []*JobStats
	for _, id := range ids {
		st := stats[id]
		switch {
		case st == nil:
		case st.State == StateReserved:
			failed[id] = ErrReserved
		case st.State != StateBuried:
			todo = append(todo, st)
		}
	}
	held, err := c.reserveMany(ctx, todo, failed)
	if err != nil {
		return nil, err
	}
	var undo []*JobStats
	err = c.pipeline(ctx, len(held), func(i int) (string, error) {
		return fmt.Sprintf("bury %d %d", held[i].ID, held[i].Pri), nil
	}, func(i int, r reply) error {
		if err := expect("bury", r, "BURIED"); err != nil {
			failed[held[i].ID] = err
			undo = append(undo, held[i])
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return failed, c.restoreMany(ctx, undo)
}

// MoveMany moves jobs to tube and keeps their state (see Replace), in a fixed
// number of pipelined round trips however many jobs there are. It returns the
// new ID of each moved job and the error of each job that failed.
func (c *Conn) MoveMany(ctx context.Context, ids []uint64, tube string) (map[uint64]uint64, map[uint64]error, error) {
	if err := checkTube(tube); err != nil {
		return nil, nil, err
	}
	failed := map[uint64]error{}
	stats, err := c.statsByID(ctx, ids, failed)
	if err != nil {
		return nil, nil, err
	}
	var todo []*JobStats
	for _, id := range ids {
		if st := stats[id]; st != nil {
			if st.State == StateReserved {
				failed[id] = ErrReserved
				continue
			}
			todo = append(todo, st)
		}
	}
	// Reserve the old jobs, keeping their bodies.
	bodies := map[uint64][]byte{}
	var held []*JobStats
	err = c.pipeline(ctx, len(todo), func(i int) (string, error) {
		return "reserve-job " + strconv.FormatUint(todo[i].ID, 10), nil
	}, func(i int, r reply) error {
		if err := expect("reserve-job", r, "RESERVED"); err != nil {
			failed[todo[i].ID] = err
			return nil
		}
		bodies[todo[i].ID] = r.data
		held = append(held, todo[i])
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(held) == 0 {
		return map[uint64]uint64{}, failed, nil
	}

	// Put the new jobs. Buried ones are put delayed, so that no worker can
	// reserve them before they are buried.
	newIDs := map[uint64]uint64{}
	putBuried := map[uint64]bool{}
	var undo []*JobStats
	if err := c.Use(ctx, tube); err != nil {
		return nil, nil, errors.Join(err, c.restoreMany(ctx, held))
	}
	err = c.pipelineBodies(ctx, len(held), func(i int) (string, []byte, error) {
		st := held[i]
		var delay int64
		switch st.State {
		case StateDelayed:
			delay = max(st.TimeLeft, 1)
		case StateBuried:
			delay = 3600
		}
		body := bodies[st.ID]
		if body == nil {
			body = []byte{}
		}
		return fmt.Sprintf("put %d %d %d %d", st.Pri, delay, st.TTR, len(body)), body, nil
	}, func(i int, r reply) error {
		st := held[i]
		if err := expect("put", r, "INSERTED", "BURIED"); err != nil {
			failed[st.ID] = err
			undo = append(undo, st)
			return nil
		}
		id, err := r.id("put")
		if err != nil {
			return err
		}
		newIDs[st.ID] = id
		putBuried[st.ID] = r.word(0) == "BURIED"
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	// Bury the new copies of buried jobs.
	var toBury []*JobStats
	for _, st := range held {
		if st.State == StateBuried && newIDs[st.ID] != 0 && !putBuried[st.ID] {
			toBury = append(toBury, st)
		}
	}
	var drop []uint64 // new copies to remove when burying them failed
	for _, step := range []string{"reserve-job", "bury"} {
		var next []*JobStats
		err = c.pipeline(ctx, len(toBury), func(i int) (string, error) {
			if step == "bury" {
				return fmt.Sprintf("bury %d %d", newIDs[toBury[i].ID], toBury[i].Pri), nil
			}
			return "reserve-job " + strconv.FormatUint(newIDs[toBury[i].ID], 10), nil
		}, func(i int, r reply) error {
			ok := "RESERVED"
			if step == "bury" {
				ok = "BURIED"
			}
			if err := expect(step, r, ok); err != nil {
				// Give up on this one: remove the copy, put the old job back.
				st := toBury[i]
				failed[st.ID] = err
				undo = append(undo, st)
				drop = append(drop, newIDs[st.ID])
				delete(newIDs, st.ID)
				return nil
			}
			next = append(next, toBury[i])
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		toBury = next
	}
	if _, err := c.DeleteMany(ctx, drop); err != nil {
		return nil, nil, err
	}
	if err := c.restoreMany(ctx, undo); err != nil {
		return nil, nil, err
	}

	// Delete the old jobs (reserved by this connection).
	var old []uint64
	for _, st := range held {
		if newIDs[st.ID] != 0 {
			old = append(old, st.ID)
		}
	}
	err = c.pipeline(ctx, len(old), func(i int) (string, error) {
		return "delete " + strconv.FormatUint(old[i], 10), nil
	}, func(i int, r reply) error {
		if err := expect("delete", r, "DELETED"); err != nil {
			failed[old[i]] = fmt.Errorf("new job %d created, but deleting job %d failed: %w", newIDs[old[i]], old[i], err)
		}
		return nil
	})
	return newIDs, failed, err
}

// statsByID returns the statistics of ids; missing jobs get ErrNotFound in failed.
func (c *Conn) statsByID(ctx context.Context, ids []uint64, failed map[uint64]error) (map[uint64]*JobStats, error) {
	found, err := c.StatsJobs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]*JobStats, len(found))
	for _, st := range found {
		out[st.ID] = st
	}
	for _, id := range ids {
		if out[id] == nil {
			failed[id] = ErrNotFound
		}
	}
	return out, nil
}

// reserveMany reserves the given jobs by ID and returns the ones it holds.
func (c *Conn) reserveMany(ctx context.Context, jobs []*JobStats, failed map[uint64]error) ([]*JobStats, error) {
	var held []*JobStats
	err := c.pipeline(ctx, len(jobs), func(i int) (string, error) {
		return "reserve-job " + strconv.FormatUint(jobs[i].ID, 10), nil
	}, func(i int, r reply) error {
		if err := expect("reserve-job", r, "RESERVED"); err != nil {
			failed[jobs[i].ID] = err
			return nil
		}
		held = append(held, jobs[i])
		return nil
	})
	return held, err
}

// restoreMany puts jobs this connection reserved back into their old state.
func (c *Conn) restoreMany(ctx context.Context, jobs []*JobStats) error {
	return c.pipeline(ctx, len(jobs), func(i int) (string, error) {
		st := jobs[i]
		switch st.State {
		case StateBuried:
			return fmt.Sprintf("bury %d %d", st.ID, st.Pri), nil
		case StateDelayed:
			return fmt.Sprintf("release %d %d %d", st.ID, st.Pri, max(st.TimeLeft, 0)), nil
		}
		return fmt.Sprintf("release %d %d 0", st.ID, st.Pri), nil
	}, func(int, reply) error { return nil })
}

// BuryJob buries a ready or delayed job (by reserving it first).
func (c *Conn) BuryJob(ctx context.Context, id uint64) error {
	st, err := c.StatsJob(ctx, id)
	if err != nil {
		return err
	}
	switch st.State {
	case StateReserved:
		return ErrReserved
	case StateBuried:
		return nil
	}
	if _, err := c.ReserveJob(ctx, id); err != nil {
		return err
	}
	if err := c.Bury(ctx, id, st.Pri); err != nil {
		_ = c.restoreMany(ctx, []*JobStats{st})
		return err
	}
	return nil
}

// SortTubes sorts tube names, keeping "default" first.
func SortTubes(tubes []string) {
	slices.SortFunc(tubes, func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "default":
			return -1
		case b == "default":
			return 1
		case a < b:
			return -1
		}
		return 1
	})
}
