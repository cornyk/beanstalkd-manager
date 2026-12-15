package beanstalk

import (
	"bufio"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A change must not fail because the pooled connection died while it was idle
// (server restart), nor when the dead connection is merely silent (sleep).
func TestPoolChecksIdleConns(t *testing.T) {
	defer func(a, b time.Duration) { checkAfter, checkTimeout = a, b }(checkAfter, checkTimeout)
	for _, dead := range []string{"closed", "silent"} {
		t.Run(dead, func(t *testing.T) {
			checkAfter, checkTimeout = time.Hour, 100*time.Millisecond
			var dials, deletes atomic.Int32
			var first net.Conn // server side of the first connection
			var silent atomic.Bool
			p := NewPool(func(context.Context) (net.Conn, error) {
				cl, srv := net.Pipe()
				n := dials.Add(1)
				if n == 1 {
					first = srv
				}
				go func() {
					r := bufio.NewReader(srv)
					for {
						line, err := r.ReadString('\n')
						if err != nil {
							return
						}
						if n == 1 && silent.Load() {
							continue
						}
						if strings.HasPrefix(line, "delete") {
							deletes.Add(1)
							srv.Write([]byte("DELETED\r\n"))
						} else {
							srv.Write([]byte("USING default\r\n"))
						}
					}
				}()
				return cl, nil
			}, 2)
			defer p.Close()
			del := func() error {
				return p.Do(context.Background(), func(c *Conn) error { return c.Delete(context.Background(), 1) })
			}
			if err := del(); err != nil {
				t.Fatal(err)
			}
			checkAfter = 0
			if err := del(); err != nil || dials.Load() != 1 {
				t.Fatalf("a live connection must be kept: %v, %d dials", err, dials.Load())
			}
			if silent.Store(true); dead == "closed" {
				first.Close()
			}
			if err := del(); err != nil || dials.Load() != 2 || deletes.Load() != 3 {
				t.Fatalf("after the connection died: %v, %d dials, %d deletes", err, dials.Load(), deletes.Load())
			}
		})
	}
}
