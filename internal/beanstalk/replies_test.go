package beanstalk

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Each command with the unusual answers of the server.
func TestCommandReplies(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		replies []string
		call    func(c *Conn) error
		want    string // part of the error; "" for success
	}{
		"kick-job":            {[]string{"KICKED\r\n"}, func(c *Conn) error { return c.KickJob(ctx, 1) }, ""},
		"kick-job missing":    {[]string{"NOT_FOUND\r\n"}, func(c *Conn) error { return c.KickJob(ctx, 1) }, "NOT_FOUND"},
		"kick":                {[]string{"USING t\r\n", "OUT_OF_MEMORY\r\n"}, func(c *Conn) error { _, err := c.Kick(ctx, "t", 1); return err }, "kick: OUT_OF_MEMORY"},
		"kick bad tube":       {nil, func(c *Conn) error { _, err := c.Kick(ctx, "-t", 1); return err }, "invalid tube name"},
		"watch":               {[]string{"INTERNAL_ERROR\r\n"}, func(c *Conn) error { _, err := c.Watch(ctx, "t"); return err }, "INTERNAL_ERROR"},
		"watch bad tube":      {nil, func(c *Conn) error { _, err := c.Watch(ctx, ""); return err }, "invalid tube name"},
		"ignore the last":     {[]string{"NOT_IGNORED\r\n"}, func(c *Conn) error { _, err := c.Ignore(ctx, "t"); return err }, "NOT_IGNORED"},
		"ignore bad tube":     {nil, func(c *Conn) error { _, err := c.Ignore(ctx, " "); return err }, "invalid tube name"},
		"put too big":         {[]string{"USING t\r\n", "JOB_TOO_BIG\r\n"}, func(c *Conn) error { _, _, err := c.Put(ctx, "t", 1, 0, 1, []byte("x")); return err }, "JOB_TOO_BIG"},
		"put while draining":  {[]string{"USING t\r\n", "DRAINING\r\n"}, func(c *Conn) error { _, _, err := c.Put(ctx, "t", 1, 0, 1, nil); return err }, "DRAINING"},
		"put bad tube":        {nil, func(c *Conn) error { _, _, err := c.Put(ctx, "a b", 1, 0, 1, nil); return err }, "invalid tube name"},
		"put without ID":      {[]string{"USING t\r\n", "INSERTED\r\n"}, func(c *Conn) error { _, _, err := c.Put(ctx, "t", 1, 0, 1, nil); return err }, "put"},
		"release buried":      {[]string{"BURIED\r\n"}, func(c *Conn) error { return c.Release(ctx, 1, 1, 0) }, "release: BURIED"},
		"peek reserved":       {nil, func(c *Conn) error { _, err := c.PeekState(ctx, "t", "reserved"); return err }, "cannot peek"},
		"peek bad tube":       {nil, func(c *Conn) error { _, err := c.PeekState(ctx, "-", "ready"); return err }, "invalid tube name"},
		"pause bad tube":      {nil, func(c *Conn) error { return c.PauseTube(ctx, "-", 1) }, "invalid tube name"},
		"reserve timed out":   {[]string{"TIMED_OUT\r\n"}, func(c *Conn) error { _, err := c.Reserve(ctx, 1); return err }, "TIMED_OUT"},
		"reserve deadline":    {[]string{"DEADLINE_SOON\r\n"}, func(c *Conn) error { _, err := c.Reserve(ctx, -1); return err }, "DEADLINE_SOON"},
		"connection closed":   {nil, func(c *Conn) error { c.Close(); return c.Touch(ctx, 1) }, "closed"},
		"closed, many":        {nil, func(c *Conn) error { c.Close(); _, err := c.DeleteMany(ctx, []uint64{1}); return err }, "closed"},
		"lost in the middle":  {[]string{"DELETED\r\n"}, func(c *Conn) error { _, err := c.DeleteMany(ctx, []uint64{1, 2}); return err }, "EOF"},
		"clear: delete fails": {[]string{"USING t\r\n", "FOUND 1 0\r\n\r\n", "OUT_OF_MEMORY\r\n"}, func(c *Conn) error { _, err := c.Clear(ctx, "t", StateReady, 5, nil); return err }, "OUT_OF_MEMORY"},
		"clear: peek fails":   {[]string{"USING t\r\n", "INTERNAL_ERROR\r\n"}, func(c *Conn) error { _, err := c.Clear(ctx, "t", StateReady, 5, nil); return err }, "INTERNAL_ERROR"},
	} {
		c, _ := fakeServer(t, tc.replies...)
		err := tc.call(c)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: want %q, got %v", name, tc.want, err)
		}
	}
	c, _ := fakeServer(t, "USING t\r\n", "BURIED 7\r\n")
	if id, buried, err := c.Put(ctx, "t", 1, 0, 1, nil); id != 7 || !buried || err != nil {
		t.Errorf("a job the server buried: %d, %v, %v", id, buried, err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Clear(stopped, "t", StateReady, 5, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled clear: %v", err)
	}
}

func stats(id, state, left string) string {
	y := "---\nid: " + id + "\ntube: t\nstate: " + state + "\npri: 5\nttr: 60\ndelay: 100\ntime-left: " + left + "\n"
	return "OK " + itoa(len(y)) + "\r\n" + y + "\r\n"
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// When a step fails the old job goes back to the state it was in.
func TestRestoreAfterFailure(t *testing.T) {
	ctx := context.Background()
	tube := "new"
	replace := func(c *Conn) error { _, err := c.Replace(ctx, 7, Rewrite{Tube: &tube}); return err }
	for name, tc := range map[string]struct {
		call    func(c *Conn) error
		replies []string
		restore string // the command that must be sent last
	}{
		"ready":                      {replace, []string{stats("7", "ready", "0"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "JOB_TOO_BIG\r\n", "RELEASED\r\n"}, "release 7 5 0\r\n"},
		"delayed":                    {replace, []string{stats("7", "delayed", "42"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "JOB_TOO_BIG\r\n", "RELEASED\r\n"}, "release 7 5 42\r\n"},
		"buried":                     {replace, []string{stats("7", "buried", "0"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "DRAINING\r\n", "BURIED\r\n"}, "bury 7 5\r\n"},
		"new job cannot be reserved": {replace, []string{stats("7", "buried", "0"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "INSERTED 8\r\n", "NOT_FOUND\r\n", "DELETED\r\n", "BURIED\r\n"}, "delete 8\r\nbury 7 5\r\n"},
		"new job cannot be buried":   {replace, []string{stats("7", "buried", "0"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "INSERTED 8\r\n", "RESERVED 8 0\r\n\r\n", "NOT_FOUND\r\n", "DELETED\r\n", "BURIED\r\n"}, "delete 8\r\nbury 7 5\r\n"},
		"bury a ready job":           {func(c *Conn) error { return c.BuryJob(ctx, 7) }, []string{stats("7", "ready", "0"), "RESERVED 7 0\r\n\r\n", "NOT_FOUND\r\n", "RELEASED\r\n"}, "release 7 5 0\r\n"},
		"bury a delayed job":         {func(c *Conn) error { return c.BuryJob(ctx, 7) }, []string{stats("7", "delayed", "42"), "RESERVED 7 0\r\n\r\n", "NOT_FOUND\r\n", "RELEASED\r\n"}, "release 7 5 42\r\n"},
		"bury many": {func(c *Conn) error {
			failed, err := c.BuryMany(ctx, []uint64{7})
			if err != nil {
				return nil // reported as an unexpected success below
			}
			return failed[7]
		}, []string{stats("7", "delayed", "42"), "RESERVED 7 0\r\n\r\n", "OUT_OF_MEMORY\r\n", "RELEASED\r\n"}, "release 7 5 42\r\n"},
	} {
		c, got := fakeServer(t, tc.replies...)
		if err := tc.call(c); err == nil {
			t.Errorf("%s: want an error", name)
		}
		c.Close()
		if !strings.HasSuffix(got.String(), tc.restore) {
			t.Errorf("%s: sent %q, want it to end with %q", name, got, tc.restore)
		}
	}

	// The new job exists but the old one could not be deleted: both IDs are reported.
	c, _ := fakeServer(t, stats("7", "ready", "0"), "RESERVED 7 0\r\n\r\n", "USING new\r\n", "INSERTED 8\r\n", "NOT_FOUND\r\n")
	if id, err := c.Replace(ctx, 7, Rewrite{Tube: &tube}); id != 8 || !errors.Is(err, ErrNotFound) {
		t.Errorf("old job not deleted: %d, %v", id, err)
	}
	for _, call := range []func(c *Conn) error{replace, func(c *Conn) error { return c.BuryJob(ctx, 7) }} {
		c, _ := fakeServer(t, stats("7", "reserved", "9"))
		if err := call(c); !errors.Is(err, ErrReserved) {
			t.Errorf("a reserved job: %v", err)
		}
		c, _ = fakeServer(t, "NOT_FOUND\r\n")
		if err := call(c); !errors.Is(err, ErrNotFound) {
			t.Errorf("a missing job: %v", err)
		}
	}
	c, got := fakeServer(t, stats("7", "buried", "0"))
	if err := c.BuryJob(ctx, 7); err != nil || strings.Contains(got.String(), "reserve") {
		t.Errorf("already buried: %v, sent %q", err, got)
	}
}
