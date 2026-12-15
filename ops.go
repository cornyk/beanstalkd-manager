package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// Long operations (clearing a tube, exporting, importing) run in the
// background. The UI gets "op:progress" and "op:done" events and can cancel
// them with CancelOp.

// OpProgress is sent while an operation runs.
type OpProgress struct {
	ID    string `json:"id"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"` // 0 when unknown
}

// OpDone is sent when an operation ends.
type OpDone struct {
	ID       string `json:"id"`
	Done     int64  `json:"done"`
	Error    string `json:"error"`
	Canceled bool   `json:"canceled"`
}

type progressFunc func(done, total int64)

// emit sends an event to the UI (not in tests, which have no Wails context).
func (a *App) emit(name string, data any) {
	if a.live {
		eventsEmit(a.ctx, name, data)
	}
}

// startOp runs fn in the background and returns its ID. Progress events are
// throttled.
func (a *App) startOp(s *server, fn func(ctx context.Context, progress progressFunc) (int64, error)) string {
	release := a.hold(s)
	ctx, cancel := context.WithCancel(a.ctx)
	a.opsMu.Lock()
	a.opSeq++
	id := "op" + strconv.Itoa(a.opSeq)
	a.ops[id] = cancel
	a.opsMu.Unlock()

	var mu sync.Mutex
	var last time.Time
	progress := func(done, total int64) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(last) < 100*time.Millisecond {
			return
		}
		last = time.Now()
		a.emit("op:progress", OpProgress{ID: id, Done: done, Total: total})
	}
	go func() {
		done, err := fn(ctx, progress)
		cancel()
		release()
		a.opsMu.Lock()
		delete(a.ops, id)
		a.opsMu.Unlock()
		res := OpDone{ID: id, Done: done}
		if errors.Is(err, context.Canceled) {
			res.Canceled = true
		} else if err != nil {
			res.Error = friendly(err).Error()
		}
		a.emit("op:done", res)
	}()
	return id
}

// CancelOp cancels a running operation.
func (a *App) CancelOp(id string) {
	a.opsMu.Lock()
	cancel := a.ops[id]
	a.opsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ---------- Clearing ----------

// ClearTube deletes all jobs of tube in state (ready, delayed or buried) in
// the background and returns the operation ID.
func (a *App) ClearTube(name, tube, state string) (string, error) {
	switch state {
	case beanstalk.StateReady, beanstalk.StateDelayed, beanstalk.StateBuried:
	default:
		return "", i18n.Errorf("app.badstate", state)
	}
	if !beanstalk.ValidTube(tube) {
		return "", badTube(tube)
	}
	s, err := a.srv(name, true)
	if err != nil {
		return "", err
	}
	return a.startOp(s, func(ctx context.Context, progress progressFunc) (int64, error) {
		var n int64
		err := s.pool.Do(ctx, func(c *beanstalk.Conn) error {
			var err error
			n, err = clear(ctx, c, tube, state, progress)
			return err
		})
		return n, err
	}), nil
}

// clearByScan is the count above which clear finds the jobs by scanning IDs
// (pipelined, a few round trips per thousands of IDs) instead of peeking one
// job at a time (two round trips per job, slow through a tunnel).
const clearByScan = 20

func clear(ctx context.Context, c *beanstalk.Conn, tube, state string, progress progressFunc) (int64, error) {
	st, err := c.StatsTube(ctx, tube)
	if errors.Is(err, beanstalk.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	total := st.Int("current-jobs-" + state)
	var deleted int64
	if total > clearByScan {
		below, err := c.NewestID(ctx, []string{tube})
		if err != nil {
			return 0, err
		}
		below++
		match := func(j *beanstalk.JobStats) bool { return j.Tube == tube && j.State == state }
		for below > 0 && deleted < total {
			// Stop as soon as every job the statistics counted is found.
			res, err := c.Scan(ctx, below, match, int(min(1000, total-deleted)), 1<<20)
			if err != nil {
				return deleted, err
			}
			ids := make([]uint64, len(res.Jobs))
			for i, j := range res.Jobs {
				ids[i] = j.ID
			}
			failed, err := c.DeleteMany(ctx, ids)
			if err != nil {
				return deleted, err
			}
			deleted += int64(len(ids) - len(failed))
			progress(deleted, total)
			below = res.Next
			if err := ctx.Err(); err != nil {
				return deleted, err
			}
		}
	}
	// Jobs that arrived meanwhile (or all of them, for small counts).
	n, err := c.Clear(ctx, tube, state, 1<<62, func(n int) { progress(deleted+int64(n), max(total, deleted+int64(n))) })
	return deleted + int64(n), err
}

// ---------- Export and import ----------

// ExportedJob is one line of an export file (JSON Lines).
type ExportedJob struct {
	ID    uint64 `json:"id,omitempty"`
	Tube  string `json:"tube"`
	State string `json:"state,omitempty"` // ready (default), delayed or buried
	Pri   uint32 `json:"pri"`
	Delay uint32 `json:"delay,omitempty"` // seconds left for delayed jobs
	TTR   uint32 `json:"ttr"`
	Body  string `json:"body"` // Base64
}

// ExportRequest selects the jobs to export: the given IDs, or else all jobs
// matching Tube and State (empty means all).
type ExportRequest struct {
	IDs   []uint64 `json:"ids"`
	Tube  string   `json:"tube"`
	State string   `json:"state"`
}

// ExportJobs asks for a file and writes the selected jobs to it in the
// background. It returns the operation ID, or "" when the user cancelled.
func (a *App) ExportJobs(name string, req ExportRequest) (string, error) {
	if !validState(req.State) {
		return "", i18n.Errorf("app.badstate", req.State)
	}
	s, err := a.srv(name, false)
	if err != nil {
		return "", err
	}
	defer a.hold(s)() // the file dialog may stay open for long
	def := "jobs"
	if req.Tube != "" {
		def = req.Tube
	}
	p, err := saveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: i18n.T("dlg.export"), DefaultFilename: strings.NewReplacer("/", "_", ";", "_").Replace(def) + ".jsonl",
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("dlg.jsonl"), Pattern: "*.jsonl"}},
	})
	if err != nil || p == "" {
		return "", err
	}
	return a.startOp(s, func(ctx context.Context, progress progressFunc) (int64, error) {
		return exportJobs(ctx, s, req, p, progress)
	}), nil
}

func exportJobs(ctx context.Context, s *server, req ExportRequest, path string, progress progressFunc) (int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	var n int64
	// Bodies are fetched and written a few jobs at a time, so that memory does
	// not depend on how large the jobs are.
	write := func(c *beanstalk.Conn, jobs []*beanstalk.JobStats) error {
		for start := 0; start < len(jobs); start += exportBatch {
			batch := jobs[start:min(start+exportBatch, len(jobs))]
			ids := make([]uint64, len(batch))
			for i, j := range batch {
				ids[i] = j.ID
			}
			bodies, err := c.PeekMany(ctx, ids, 0)
			if err != nil {
				return err
			}
			for _, j := range batch {
				b, ok := bodies[j.ID]
				if !ok {
					continue // deleted in the meantime
				}
				e := ExportedJob{ID: j.ID, Tube: j.Tube, Pri: j.Pri, TTR: uint32(j.TTR), Body: base64.StdEncoding.EncodeToString(b)}
				switch j.State {
				case beanstalk.StateDelayed:
					e.State, e.Delay = j.State, uint32(max(j.TimeLeft, 0))
				case beanstalk.StateBuried:
					e.State = j.State
				}
				if err := enc.Encode(e); err != nil {
					return err
				}
				n++
			}
		}
		return nil
	}
	err = s.pool.Do(ctx, func(c *beanstalk.Conn) error {
		if len(req.IDs) > 0 {
			jobs, err := c.StatsJobs(ctx, req.IDs)
			if err != nil {
				return err
			}
			return write(c, jobs)
		}
		tubes, err := c.ListTubes(ctx)
		if err != nil {
			return err
		}
		newest, err := c.NewestID(ctx, tubes)
		if err != nil {
			return err
		}
		match := func(j *beanstalk.JobStats) bool {
			return (req.Tube == "" || j.Tube == req.Tube) && (req.State == "" || j.State == req.State)
		}
		// Oldest first in the file, so that importing keeps the order: collect
		// newest-first pages (statistics only), then write them in reverse.
		var pages [][]*beanstalk.JobStats
		for below := newest + 1; below > 0; {
			res, err := c.Scan(ctx, below, match, 1000, 1<<20)
			if err != nil {
				return err
			}
			pages = append(pages, res.Jobs)
			below = res.Next
			progress(int64(newest+1-below), int64(newest))
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		for i := len(pages) - 1; i >= 0; i-- {
			p := pages[i]
			for l, r := 0, len(p)-1; l < r; l, r = l+1, r-1 {
				p[l], p[r] = p[r], p[l]
			}
			if err := write(c, p); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		err = w.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return n, err
}

// exportBatch is how many job bodies an export fetches at a time.
const exportBatch = 20

// ImportJobs asks for an export file and puts its jobs in the background,
// into their own tubes or, when tube is set, all into tube. States and the
// remaining delays are restored. It returns the operation ID, or "" when the
// user cancelled.
func (a *App) ImportJobs(name, tube string) (string, error) {
	s, err := a.srv(name, true)
	if err != nil {
		return "", err
	}
	defer a.hold(s)() // the file dialog may stay open for long
	tube = strings.TrimSpace(tube)
	if tube != "" && !beanstalk.ValidTube(tube) {
		return "", badTube(tube)
	}
	p, err := openFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   i18n.T("dlg.import"),
		Filters: []runtime.FileFilter{{DisplayName: i18n.T("dlg.jsonl"), Pattern: "*.jsonl;*.json;*.txt"}},
	})
	if err != nil || p == "" {
		return "", err
	}
	jobs, err := readExport(p, tube)
	if err != nil {
		return "", err
	}
	return a.startOp(s, func(ctx context.Context, progress progressFunc) (int64, error) {
		return importJobs(ctx, s, jobs, progress)
	}), nil
}

type importJob struct {
	ExportedJob
	body []byte
}

// readExport reads and checks a whole export file before anything is put.
func readExport(path, tube string) ([]importJob, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []importJob
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var j importJob
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&j.ExportedJob); err != nil {
			return nil, i18n.Errorf("app.importline", i+1, err)
		}
		if tube != "" {
			j.Tube = tube
		}
		if !beanstalk.ValidTube(j.Tube) {
			return nil, i18n.Errorf("app.importline", i+1, badTube(j.Tube))
		}
		switch j.State {
		case "", beanstalk.StateReady, beanstalk.StateDelayed, beanstalk.StateBuried:
		default:
			return nil, i18n.Errorf("app.importline", i+1, i18n.Errorf("app.badstate", j.State))
		}
		if j.body, err = base64.StdEncoding.DecodeString(j.Body); err != nil {
			return nil, i18n.Errorf("app.importline", i+1, fmt.Errorf("body: %w", err))
		}
		out = append(out, j)
	}
	if len(out) == 0 {
		return nil, i18n.Errorf("app.importempty")
	}
	return out, nil
}

func importJobs(ctx context.Context, s *server, jobs []importJob, progress progressFunc) (int64, error) {
	var n int64
	err := s.pool.Do(ctx, func(c *beanstalk.Conn) error {
		for _, j := range jobs {
			if err := ctx.Err(); err != nil {
				return err
			}
			delay := j.Delay
			switch j.State {
			case beanstalk.StateBuried:
				delay = 3600 // not reservable until it is buried
			case beanstalk.StateDelayed:
			default:
				delay = 0
			}
			id, buried, err := c.Put(ctx, j.Tube, j.Pri, delay, j.TTR, j.body)
			if err != nil {
				return err
			}
			if j.State == beanstalk.StateBuried && !buried {
				if err := c.BuryJob(ctx, id); err != nil {
					return err
				}
			}
			n++
			progress(n, int64(len(jobs)))
		}
		return nil
	})
	return n, err
}
