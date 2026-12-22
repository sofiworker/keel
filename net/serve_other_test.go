//go:build windows || aix || solaris

package net

import (
	"bytes"
	"context"
	"errors"
	"io"
	stdnet "net"
	"testing"
	"time"

	"github.com/sofiworker/keel/net/poller"
)

type runtimeHandler struct {
	echoHandler
	boot       chan stdnet.Addr
	bootErr    error
	openAction Action
}

func (h *runtimeHandler) OnBoot(s *Server) error { h.boot <- s.Addr(); return h.bootErr }
func (h *runtimeHandler) OnOpen(c Conn) ([]byte, Action) {
	h.opened <- c
	return []byte("hi"), h.openAction
}

func TestRuntimeServerActions(t *testing.T) {
	for _, action := range []Action{ActionNone, ActionClose, ActionShutdown} {
		h := &runtimeHandler{echoHandler: echoHandler{opened: make(chan Conn, 1)}, boot: make(chan stdnet.Addr, 1), openAction: action}
		engine, err := poller.NewEngine()
		if err != nil {
			t.Fatal(err)
		}
		s := New(h, WithEngine(engine), WithReadBufferSize(8200))
		done := make(chan error, 1)
		go func() { done <- s.Serve("127.0.0.1:0") }()
		var addr stdnet.Addr
		select {
		case addr = <-h.boot:
		case err := <-done:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("boot timeout")
		}
		client, err := stdnet.DialTimeout("tcp", addr.String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = client.SetDeadline(time.Now().Add(5 * time.Second))
		welcome := make([]byte, 2)
		if _, err := io.ReadFull(client, welcome); err != nil || string(welcome) != "hi" {
			t.Fatalf("open: %s %v", welcome, err)
		}
		c := <-h.opened
		if action == ActionNone {
			if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			payload := bytes.Repeat([]byte("abcdefgh"), 16384)
			if _, err := client.Write(payload); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, len(payload))
			if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("large echo: %v", err)
			}
		}
		_ = client.Close()
		select {
		case <-c.Context().Done():
		case <-time.After(3 * time.Second):
			t.Fatal("close timeout")
		}
		if action != ActionShutdown {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			err = s.Stop(ctx)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("stop timeout")
		}
		if h.closed.Load() != 1 || s.CountConnections() != 0 {
			t.Fatalf("closed=%d conns=%d", h.closed.Load(), s.CountConnections())
		}
	}
}

func TestRuntimeServerBootFailure(t *testing.T) {
	h := &runtimeHandler{boot: make(chan stdnet.Addr, 1), bootErr: errors.New("boot failure")}
	s := New(h)
	if err := s.Serve("127.0.0.1:0"); !errors.Is(err, h.bootErr) {
		t.Fatal(err)
	}
	if err := s.Stop(context.Background()); !errors.Is(err, h.bootErr) {
		t.Fatal(err)
	}
}

func TestRuntimeStopBeforeServe(t *testing.T) {
	s := New(&echoHandler{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Stop(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.Serve("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	if err := s.Serve("127.0.0.1:0"); !errors.Is(err, stdnet.ErrClosed) {
		t.Fatalf("second Serve: %v", err)
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type shutdownOnTick struct{ echoHandler }

func (h *shutdownOnTick) OnTick() (time.Duration, Action) {
	if h.ticks.Add(1) == 1 {
		return 5 * time.Millisecond, ActionNone
	}
	return 0, ActionShutdown
}

func TestRuntimeTickShutdown(t *testing.T) {
	h := &shutdownOnTick{}
	s := New(h)
	done := make(chan error, 1)
	go func() { done <- s.Serve("127.0.0.1:0") }()
	select {
	case err := <-done:
		if err != nil || h.ticks.Load() != 2 {
			t.Fatalf("ticks=%d err=%v", h.ticks.Load(), err)
		}
	case <-time.After(3 * time.Second):
		s.shutdown()
		t.Fatal("tick did not shut down server")
	}
}
