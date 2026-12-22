//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package net

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofiworker/keel/net/poller"
)

// Use a virtual clock so every reader is parked before the deadline changes.
func TestPendingReadDeadlines(t *testing.T) {
	for _, tt := range []struct {
		name string
		set  func(*conn, time.Time) error
	}{
		{"SetReadDeadline", (*conn).SetReadDeadline},
		{"SetDeadline", (*conn).SetDeadline},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := &conn{inbound: poller.NewRingBuffer(16), readWait: make(chan struct{}, 1)}
				defer func() {
					c.mu.Lock()
					c.closed = true
					close(c.readWait)
					c.mu.Unlock()
				}()
				set := func(d time.Time) {
					t.Helper()
					if err := tt.set(c, d); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
				}
				const readers = 4
				result := make(chan error, readers)
				for range readers {
					go func() {
						var b [1]byte
						_, err := c.Read(b[:])
						result <- err
					}()
				}
				synctest.Wait()
				set(time.Now().Add(time.Second))
				set(time.Now().Add(3 * time.Second))
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if len(result) != 0 {
					t.Fatal("original deadline fired after extension")
				}
				set(time.Time{})
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if len(result) != 0 {
					t.Fatal("cleared deadline fired")
				}
				set(time.Now().Add(-time.Second))
				if n := len(result); n != readers {
					t.Fatalf("deadline woke %d of %d readers", n, readers)
				}
				for range readers {
					if err := <-result; !errors.Is(err, os.ErrDeadlineExceeded) {
						t.Fatalf("Read = %v, want deadline exceeded", err)
					}
				}
			})
		})
	}
}
