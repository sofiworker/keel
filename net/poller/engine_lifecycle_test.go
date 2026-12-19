//go:build linux || windows || darwin || freebsd || netbsd || openbsd || dragonfly || aix || solaris

package poller

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEngineConcurrentWakeAndClose(t *testing.T) {
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.Poll() }()
	ready := make(chan struct{})
	if err := e.Wake(func() { close(ready) }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("wake timed out")
	}
	var queued, executed atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				err := e.Wake(func() { executed.Add(1) })
				if errors.Is(err, ErrClosed) {
					break
				}
				if err != nil {
					t.Error(err)
					return
				}
				queued.Add(1)
			}
		})
	}
	wg.Go(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("close timeout")
	}
	if executed.Load() != queued.Load() {
		t.Fatalf("executed=%d queued=%d", executed.Load(), queued.Load())
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Poll(); err != nil {
		t.Fatalf("poll after close: %v", err)
	}
}

func TestEngineCloseBeforePoll(t *testing.T) {
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Poll(); err != nil {
		t.Fatal(err)
	}
	if err := e.Wake(nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
