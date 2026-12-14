package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
	"github.com/cornyk/beanstalkd-manager/internal/i18n"
	"github.com/cornyk/beanstalkd-manager/internal/payload"
)

// ---------- Overview ----------

// TubeInfo is one row of the tube list.
type TubeInfo struct {
	Name      string `json:"name"`
	Ready     int64  `json:"ready"`
	Urgent    int64  `json:"urgent"`
	Reserved  int64  `json:"reserved"`
	Delayed   int64  `json:"delayed"`
	Buried    int64  `json:"buried"`
	Total     int64  `json:"total"`     // jobs created in this tube since the server started
	Using     int64  `json:"using"`     // connections using the tube for put
	Watching  int64  `json:"watching"`  // connections watching it
	Waiting   int64  `json:"waiting"`   // connections waiting in reserve
	Deletes   int64  `json:"deletes"`   // delete commands for jobs of this tube
	Pause     int64  `json:"pause"`     // seconds the tube is paused for
	PauseLeft int64  `json:"pauseLeft"` // seconds until it resumes
}

// Overview is the server statistics with all tubes.
type Overview struct {
	ReadOnly bool              `json:"readOnly"`
	Stats    map[string]string `json:"stats"`
	Tubes    []TubeInfo        `json:"tubes"`
}

func (a *App) overview(s *server) (*Overview, error) {
	ctx, cancel := a.reqCtx()
	defer cancel()
	ov := &Overview{ReadOnly: s.conn.ReadOnly, Tubes: []TubeInfo{}}
	err := poolDo(ctx, s.pool, true, func(c *beanstalk.Conn) error {
		ov.Tubes = ov.Tubes[:0]
		st, err := c.Stats(ctx)
		if err != nil {
			return err
		}
		ov.Stats = st
		names, err := c.ListTubes(ctx)
		if err != nil {
			return err
		}
		beanstalk.SortTubes(names)
		all, err := c.StatsTubes(ctx, names)
		if err != nil {
			return err
		}
		for _, n := range names {
			t, ok := all[n]
			if !ok {
				continue
			}
			ov.Tubes = append(ov.Tubes, TubeInfo{
				Name: n, Ready: t.Int("current-jobs-ready"), Urgent: t.Int("current-jobs-urgent"),
				Reserved: t.Int("current-jobs-reserved"), Delayed: t.Int("current-jobs-delayed"),
				Buried: t.Int("current-jobs-buried"), Total: t.Int("total-jobs"),
				Using: t.Int("current-using"), Watching: t.Int("current-watching"), Waiting: t.Int("current-waiting"),
				Deletes: t.Int("cmd-delete"), Pause: t.Int("pause"), PauseLeft: t.Int("pause-time-left"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, friendly(err)
	}
	return ov, nil
}

// Overview returns the server statistics and the tubes of connection name.
func (a *App) Overview(name string) (*Overview, error) {
	s, err := a.srv(name, false)
	if err != nil {
		return nil, err
	}
	return a.overview(s)
}

// ---------- Listing jobs ----------

// JobRow is one job in a list.
type JobRow struct {
	*beanstalk.JobStats
	Size    int    `json:"size"` // -1 when the body was not fetched (large jobs)
	Preview string `json:"preview"`
}

// ListRequest selects jobs. Empty Tube or State means all.
type ListRequest struct {
	Tube  string `json:"tube"`
	State string `json:"state"`
	// Below continues a scan: only IDs below it are looked at. 0 starts at
	// the newest job.
	Below uint64 `json:"below"`
	Limit int    `json:"limit"`
	// Want, when above 0, is how many matching jobs the statistics say are
	// still to be found: the scan stops once it has them, instead of looking
	// through older IDs in vain.
	Want int `json:"want"`
}

// JobPage is one page of jobs, newest first.
type JobPage struct {
	Jobs []JobRow `json:"jobs"`
	// Next continues the scan (as ListRequest.Below); 0 means it reached the
	// oldest possible ID.
	Next uint64 `json:"next"`
	// Newest is the ID the scan started at: an estimate (see
	// beanstalk.NewestID), as the protocol cannot tell the newest ID.
	Newest uint64 `json:"newest"`
}

const (
	maxPageSize = 500
	// scanBudget bounds the IDs one ListJobs call looks at, so that each call
	// answers quickly even through a slow tunnel; the UI continues as needed.
	scanBudget = 50_000
	previewLen = 160
)

func validState(s string) bool {
	switch s {
	case "", beanstalk.StateReady, beanstalk.StateDelayed, beanstalk.StateReserved, beanstalk.StateBuried:
		return true
	}
	return false
}

// ListJobs returns jobs matching req, newest first. The protocol cannot list
// jobs, so this scans job IDs downwards (see beanstalk.Scan).
func (a *App) ListJobs(name string, req ListRequest) (*JobPage, error) {
	if !validState(req.State) {
		return nil, i18n.Errorf("app.badstate", req.State)
	}
	if req.Tube != "" && !beanstalk.ValidTube(req.Tube) {
		return nil, badTube(req.Tube)
	}
	limit := min(max(req.Limit, 1), maxPageSize)
	if req.Want > 0 {
		limit = min(limit, req.Want)
	}
	page := &JobPage{Jobs: []JobRow{}}
	err := a.do(name, false, func(ctx context.Context, c *beanstalk.Conn) error {
		below := req.Below
		if below == 0 {
			tubes, err := c.ListTubes(ctx)
			if err != nil {
				return err
			}
			newest, err := c.NewestID(ctx, tubes)
			if err != nil {
				return err
			}
			page.Newest = newest
			below = newest + 1
		}
		match := func(j *beanstalk.JobStats) bool {
			return (req.Tube == "" || j.Tube == req.Tube) && (req.State == "" || j.State == req.State)
		}
		res, err := c.Scan(ctx, below, match, limit, scanBudget)
		if err != nil {
			return err
		}
		page.Next = res.Next
		ids := make([]uint64, len(res.Jobs))
		for i, j := range res.Jobs {
			ids[i] = j.ID
		}
		heads, sizes, gone, err := peekPreviews(ctx, c, ids)
		if err != nil {
			return err
		}
		for _, j := range res.Jobs {
			if gone[j.ID] {
				continue // deleted in the meantime
			}
			row := JobRow{JobStats: j, Size: -1} // -1: not fetched (over the budget)
			if b, ok := heads[j.ID]; ok {
				row.Size, row.Preview = sizes[j.ID], payload.Preview(b, previewLen)
			}
			page.Jobs = append(page.Jobs, row)
		}
		return nil
	})
	return page, err
}

// previewBudget bounds the body bytes one page of a job list transfers. The
// protocol can only send whole bodies, so with large jobs only the first rows
// get a preview (and a size); the others show none until opened.
const previewBudget = 4 << 20

// peekPreviews returns the start of each body and its full size, fetching
// bodies in batches until previewBudget is spent. The first batch is small;
// later ones are sized from the bodies seen so far, so that small jobs need
// few round trips and large ones do not overshoot the budget. Jobs it did not
// fetch are missing from both maps; jobs that disappeared are listed in gone.
func peekPreviews(ctx context.Context, c *beanstalk.Conn, ids []uint64) (heads map[uint64][]byte, sizes map[uint64]int, gone map[uint64]bool, err error) {
	heads, sizes, gone = map[uint64][]byte{}, map[uint64]int{}, map[uint64]bool{}
	spent, seen, batch := 0, 0, previewBatch
	for start := 0; start < len(ids) && spent < previewBudget; start += batch {
		if seen > 0 {
			avg := max(spent/seen, 1)
			batch = min(max((previewBudget-spent)/avg, 1), maxPageSize)
		}
		part := ids[start:min(start+batch, len(ids))]
		bodies, err := c.PeekMany(ctx, part, 0)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, id := range part {
			b, ok := bodies[id]
			if !ok {
				gone[id] = true
				continue
			}
			spent += len(b)
			seen++
			sizes[id] = len(b)
			heads[id] = b[:min(len(b), 4*previewLen)]
		}
	}
	return heads, sizes, gone, nil
}

const previewBatch = 5

// ---------- One job ----------

// JobDetail is everything about one job.
type JobDetail struct {
	Stats *beanstalk.JobStats `json:"stats"`
	// Body is the raw body in Base64; BodyText is set when it is valid UTF-8.
	// Both are left out for bodies over maxEditable (Large), which the UI
	// does not offer to edit.
	Body     string         `json:"body"`
	BodyText *string        `json:"bodyText"`
	Large    bool           `json:"large"`
	Decoded  payload.Result `json:"decoded"`
}

// maxEditable is the largest body sent to the UI for editing.
const maxEditable = 1 << 20

func detail(st *beanstalk.JobStats, body []byte) *JobDetail {
	d := &JobDetail{Stats: st, Decoded: payload.Decode(body)}
	if len(body) > maxEditable {
		d.Large = true
		return d
	}
	d.Body = base64.StdEncoding.EncodeToString(body)
	if utf8.Valid(body) {
		s := string(body)
		d.BodyText = &s
	}
	return d
}

// GetJob returns job id.
func (a *App) GetJob(name string, id uint64) (*JobDetail, error) {
	var d *JobDetail
	err := a.do(name, false, func(ctx context.Context, c *beanstalk.Conn) error {
		st, err := c.StatsJob(ctx, id)
		if err != nil {
			return jobError(id, err)
		}
		j, err := c.Peek(ctx, id)
		if err != nil {
			return jobError(id, err)
		}
		d = detail(st, j.Body)
		return nil
	})
	return d, err
}

// PeekNext returns the next job of tube in state (ready, delayed or buried),
// or nil when there is none.
func (a *App) PeekNext(name, tube, state string) (*JobDetail, error) {
	var d *JobDetail
	err := a.do(name, false, func(ctx context.Context, c *beanstalk.Conn) error {
		j, err := c.PeekState(ctx, tube, state)
		if errors.Is(err, beanstalk.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		st, err := c.StatsJob(ctx, j.ID)
		if errors.Is(err, beanstalk.ErrNotFound) {
			return nil // taken in the meantime
		}
		if err != nil {
			return err
		}
		d = detail(st, j.Body)
		return nil
	})
	return d, err
}

// ---------- Changing jobs ----------

// decodeBody converts the body typed in the UI. encoding is text, base64 or hex.
func decodeBody(body, encoding string) ([]byte, error) {
	switch encoding {
	case "", "text":
		return []byte(body), nil
	case "base64":
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(body), ""))
		if err != nil {
			return nil, i18n.Errorf("app.badbody", "Base64", err)
		}
		return b, nil
	case "hex":
		clean := strings.NewReplacer(" ", "", "\n", "", "\r", "", "\t", "", "0x", "").Replace(body)
		b, err := hex.DecodeString(clean)
		if err != nil {
			return nil, i18n.Errorf("app.badbody", "hex", err)
		}
		return b, nil
	}
	return nil, i18n.Errorf("app.badencoding", encoding)
}

// JobInput describes a job to put, or the new version of a job.
type JobInput struct {
	Tube     string `json:"tube"`
	Pri      int64  `json:"pri"`
	Delay    int64  `json:"delay"`
	TTR      int64  `json:"ttr"`
	Body     string `json:"body"`
	Encoding string `json:"encoding"` // text | base64 | hex
	// For updates: put the job into the ready queue, whatever its state.
	Ready bool `json:"ready"`
}

func u32(v int64, field string) (uint32, error) {
	if v < 0 || v > math.MaxUint32 {
		return 0, i18n.Errorf("app.badnumber", field, v)
	}
	return uint32(v), nil
}

func (in JobInput) parse() (pri, delay, ttr uint32, body []byte, err error) {
	if pri, err = u32(in.Pri, "pri"); err != nil {
		return
	}
	if delay, err = u32(in.Delay, "delay"); err != nil {
		return
	}
	if ttr, err = u32(in.TTR, "ttr"); err != nil {
		return
	}
	body, err = decodeBody(in.Body, in.Encoding)
	return
}

// PutResult is the ID of a new job.
type PutResult struct {
	ID     uint64 `json:"id"`
	Buried bool   `json:"buried"` // the server was out of memory and buried it
}

// PutJob inserts a job.
func (a *App) PutJob(name string, in JobInput) (*PutResult, error) {
	pri, delay, ttr, body, err := in.parse()
	if err != nil {
		return nil, err
	}
	var res PutResult
	err = a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		res.ID, res.Buried, err = c.Put(ctx, strings.TrimSpace(in.Tube), pri, delay, ttr, body)
		return err
	})
	return &res, err
}

// UpdateJob replaces job id with in (tube, priority, TTR, body; delay for
// delayed jobs) and keeps its state unless in.Ready is set. It returns the
// new job's ID: beanstalkd cannot change a job, so a new one is created.
func (a *App) UpdateJob(name string, id uint64, in JobInput) (uint64, error) {
	pri, delay, ttr, body, err := in.parse()
	if err != nil {
		return 0, err
	}
	tube := strings.TrimSpace(in.Tube)
	if !beanstalk.ValidTube(tube) {
		return 0, badTube(tube)
	}
	var newID uint64
	err = a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		newID, err = c.Replace(ctx, id, beanstalk.Rewrite{Tube: &tube, Pri: &pri, Delay: &delay, TTR: &ttr, Body: body, Ready: in.Ready})
		return replaceError(id, newID, err)
	})
	return newID, err
}

func replaceError(id, newID uint64, err error) error {
	if err != nil && newID != 0 {
		return tr(err, "bs.partial", newID, id, errors.Unwrap(err))
	}
	return jobError(id, err)
}

// BulkResult reports a change to several jobs.
type BulkResult struct {
	Done   int          `json:"done"`
	Failed []BulkFailed `json:"failed"`
}

// BulkFailed is a job that could not be changed.
type BulkFailed struct {
	ID    uint64 `json:"id"`
	Error string `json:"error"`
}

func (r *BulkResult) fail(id uint64, err error) {
	r.Failed = append(r.Failed, BulkFailed{ID: id, Error: err.Error()})
}

// DeleteJobs deletes jobs (except reserved ones).
func (a *App) DeleteJobs(name string, ids []uint64) (*BulkResult, error) {
	res := &BulkResult{Failed: []BulkFailed{}}
	err := a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		failed, err := c.DeleteMany(ctx, ids)
		if err != nil {
			return err
		}
		res.Done = len(ids) - len(failed)
		for _, id := range failed {
			res.fail(id, jobError(id, notFoundOrReserved(ctx, c, id)))
		}
		return nil
	})
	return res, err
}

// notFoundOrReserved tells why a delete or kick of id failed.
func notFoundOrReserved(ctx context.Context, c *beanstalk.Conn, id uint64) error {
	if st, err := c.StatsJob(ctx, id); err == nil && st.State == beanstalk.StateReserved {
		return beanstalk.ErrReserved
	}
	return beanstalk.ErrNotFound
}

// KickJobs moves buried or delayed jobs to the ready queue.
func (a *App) KickJobs(name string, ids []uint64) (*BulkResult, error) {
	res := &BulkResult{Failed: []BulkFailed{}}
	err := a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		failed, err := c.KickMany(ctx, ids)
		if err != nil {
			return err
		}
		res.Done = len(ids) - len(failed)
		for _, id := range failed {
			// kick-job answers NOT_FOUND for ready and reserved jobs too.
			if st, err := c.StatsJob(ctx, id); err == nil {
				res.fail(id, tr(beanstalk.ErrNotFound, "bs.notkickable", id, st.State))
				continue
			}
			res.fail(id, jobError(id, beanstalk.ErrNotFound))
		}
		return nil
	})
	return res, err
}

// BuryJobs buries ready or delayed jobs.
func (a *App) BuryJobs(name string, ids []uint64) (*BulkResult, error) {
	res := &BulkResult{Failed: []BulkFailed{}}
	err := a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		failed, err := c.BuryMany(ctx, ids)
		if err != nil {
			return err
		}
		res.collect(ids, failed)
		return nil
	})
	return res, err
}

// collect fills r from the per-job errors of a bulk change of ids.
func (r *BulkResult) collect(ids []uint64, failed map[uint64]error) {
	for _, id := range ids {
		if err, ok := failed[id]; ok {
			r.fail(id, jobError(id, err))
		} else {
			r.Done++
		}
	}
}

// MoveJobs moves jobs to another tube, keeping their state.
func (a *App) MoveJobs(name string, ids []uint64, tube string) (*BulkResult, error) {
	tube = strings.TrimSpace(tube)
	if !beanstalk.ValidTube(tube) {
		return nil, badTube(tube)
	}
	res := &BulkResult{Failed: []BulkFailed{}}
	err := a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		_, failed, err := c.MoveMany(ctx, ids, tube)
		if err != nil {
			return err
		}
		res.collect(ids, failed)
		return nil
	})
	return res, err
}

// ---------- Tubes ----------

// KickTube moves up to n buried jobs of tube (or, if it has none, delayed
// jobs) to the ready queue and returns how many it moved.
func (a *App) KickTube(name, tube string, n int) (int, error) {
	var kicked int
	err := a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		var err error
		kicked, err = c.Kick(ctx, tube, max(n, 1))
		return err
	})
	return kicked, err
}

// PauseTube pauses tube for seconds (0 resumes it).
func (a *App) PauseTube(name, tube string, seconds int64) error {
	d, err := u32(seconds, "delay")
	if err != nil {
		return err
	}
	return a.do(name, true, func(ctx context.Context, c *beanstalk.Conn) error {
		return c.PauseTube(ctx, tube, d)
	})
}

// ---------- Clipboard and files ----------

// CopyText copies text to the clipboard.
func (a *App) CopyText(text string) error {
	return runtime.ClipboardSetText(a.ctx, text)
}

// SaveBody saves the raw body of job id to a file the user picks. It
// returns the path, or "" when the user cancelled.
func (a *App) SaveBody(name string, id uint64) (string, error) {
	d, err := a.GetJob(name, id)
	if err != nil {
		return "", err
	}
	body, _ := base64.StdEncoding.DecodeString(d.Body)
	p, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title: i18n.T("dlg.savebody"), DefaultFilename: "job-" + uintStr(id) + ".bin",
	})
	if err != nil || p == "" {
		return "", err
	}
	return p, os.WriteFile(p, body, 0o600)
}

func badTube(name string) error { return tr(beanstalk.ErrBadTube, "bs.badtube", name) }

func uintStr(v uint64) string { return strconv.FormatUint(v, 10) }
