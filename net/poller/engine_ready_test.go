//go:build windows || darwin || freebsd || netbsd || openbsd || dragonfly || aix || solaris

package poller

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func loopbackFD(t *testing.T) (int, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	peer, err := net.DialTimeout("tcp4", ln.Addr().String(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	_ = peer.SetDeadline(time.Now().Add(4 * time.Second))
	local, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = local.Close() })
	raw, err := local.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var fd int
	if err := raw.Control(func(h uintptr) { fd = int(h) }); err != nil {
		t.Fatal(err)
	}
	return fd, peer
}

func awaitResult(t *testing.T, ch <-chan Result) Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(4 * time.Second):
		t.Fatal("completion timed out")
		return Result{}
	}
}

func TestReadyCompletion(t *testing.T) {
	fd, peer := loopbackFD(t)
	c, err := NewCompletionEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	results := make(chan Result, 8)
	submit := func(op Op) uint64 {
		t.Helper()
		id, err := c.Submit(op, func(r Result) { results <- r })
		if err != nil || id == 0 {
			t.Fatalf("submit: %d %v", id, err)
		}
		return id
	}
	if _, err := c.Submit(Op{Kind: OpConnect}, nil); !errors.Is(err, ErrNotSupported) {
		t.Fatal(err)
	}
	submit(Op{Kind: OpTimeout})
	if r := awaitResult(t, results); r != (Result{}) {
		t.Fatal(r)
	}
	read := make([]byte, 2)
	submit(Op{Kind: OpRead, FD: fd, Buf: read[:1]})
	id := submit(Op{Kind: OpRead, FD: fd, Buf: make([]byte, 1)})
	submit(Op{Kind: OpRead, FD: fd, Buf: read[1:]})
	if err := c.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if r := awaitResult(t, results); !errors.Is(r.Err, context.Canceled) {
		t.Fatalf("cancel: %+v", r)
	}
	submit(Op{Kind: OpWrite, FD: fd, Buf: []byte("ok")})
	if r := awaitResult(t, results); r.Err != nil || r.N != 2 {
		t.Fatalf("write: %+v", r)
	}
	got := make([]byte, 2)
	if _, err := io.ReadFull(peer, got); err != nil || string(got) != "ok" {
		t.Fatalf("peer read: %s %v", got, err)
	}
	if _, err := peer.Write([]byte("go")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if r := awaitResult(t, results); r.Err != nil || r.N != 1 {
			t.Fatalf("read: %+v", r)
		}
	}
	if string(read) != "go" {
		t.Fatalf("read order: %s", read)
	}
	submit(Op{Kind: OpRead, FD: fd, Buf: read})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if r := awaitResult(t, results); !errors.Is(r.Err, ErrClosed) {
		t.Fatalf("close: %+v", r)
	}
	if _, err := c.Submit(Op{Kind: OpTimeout}, nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := c.Cancel(id); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestSocketReadiness(t *testing.T) {
	for _, delay := range []time.Duration{-1, 0, time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			fd, peer := loopbackFD(t)
			e, err := NewEngine(WithPollInterval(delay))
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			if err := e.Mod(fd, true, false); !errors.Is(err, ErrNotRegistered) {
				t.Fatal(err)
			}
			events := make(chan Event, 4)
			if err := e.AddRead(fd, func(ev Event) {
				_ = e.Delete(fd)
				events <- ev
			}); err != nil {
				t.Fatal(err)
			}
			if err := e.AddWrite(fd, func(ev Event) {
				_ = e.Mod(fd, true, false)
				events <- ev
			}); err != nil {
				t.Fatal(err)
			}
			if err := e.Mod(fd, false, false); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- e.Poll() }()
			if err := e.Wake(func() { _ = e.Mod(fd, false, true) }); err != nil {
				t.Fatal(err)
			}
			select {
			case ev := <-events:
				if ev.FD != fd || !ev.Writable {
					t.Fatal(ev)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("write timeout")
			}
			if _, err := peer.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
			select {
			case ev := <-events:
				if ev.FD != fd || !ev.Readable {
					t.Fatal(ev)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("read timeout")
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("close timeout")
			}
			if err := e.Wake(func() {}); !errors.Is(err, ErrClosed) {
				t.Fatal(err)
			}
		})
	}
}
