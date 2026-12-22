//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package net

import (
	"context"
	"errors"
	"fmt"
	stdnet "net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/net/poller"
)

// The Go runtime owns the sockets (IOCP on Windows). Each reader reports
// readiness to the same dispatch loop, which serializes open, traffic and tick
// callbacks. A supplied EventEngine can also host this loop via Wake.
func (s *Server) serveImpl(addr string) error {
	ln, err := stdnet.Listen("tcp", addr)
	if err != nil {
		s.shutdown()
		return fmt.Errorf("net: listen %s: %w", addr, err)
	}
	defer ln.Close()
	s.addrMu.Lock()
	s.addr = ln.Addr()
	s.closeLn = func() { _ = ln.Close() }
	s.addrMu.Unlock()
	select {
	case <-s.stopping:
		return nil
	default:
	}
	if err := s.handler.OnBoot(s); err != nil {
		s.shutdown()
		return err
	}

	var workers sync.WaitGroup
	events := make(chan func())
	incoming := make(chan stdnet.Conn)
	var pending stdnet.Conn
	acceptErr := make(chan error, 1)
	var pollDone chan error
	if s.engine != nil {
		pollDone = make(chan error, 1)
		go func() { pollDone <- s.engine.Poll() }()
	}
	defer func() {
		s.shutdown()
		workers.Wait()
		if pending != nil {
			_ = pending.Close()
		}
		if pollDone != nil {
			<-pollDone
		}
	}()
	workers.Go(func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				acceptErr <- err
				return
			}
			select {
			case incoming <- raw:
			case <-s.stopping:
				_ = raw.Close()
				return
			}
		}
	})
	delay := time.Second
	tick := time.NewTimer(delay)
	defer tick.Stop()
	for {
		var event func()
		select {
		case <-s.stopping:
			return nil
		case err := <-acceptErr:
			if s.listenerClosed.Load() {
				// The accept worker has exited. Keep serving accepted connections.
				acceptErr = nil
				continue
			}
			if errors.Is(err, stdnet.ErrClosed) {
				return nil
			}
			return fmt.Errorf("net: accept: %w", err)
		case err := <-pollDone:
			pollDone = nil
			return err
		case raw := <-incoming:
			pending = raw
			event = func() { s.openConn(raw, events, &workers) }
		case event = <-events:
		case <-tick.C:
			event = func() {
				d, action := s.handler.OnTick()
				if action == ActionShutdown {
					s.shutdown()
					return
				}
				if d > 0 {
					delay = d
				}
				tick.Reset(delay)
			}
		}
		if s.engine == nil {
			event()
			pending = nil
			continue
		}
		done := make(chan struct{})
		if err := s.engine.Wake(func() { event(); close(done) }); err != nil {
			if errors.Is(err, poller.ErrClosed) {
				return nil
			}
			return err
		}
		select {
		case <-done:
			pending = nil
		case err := <-pollDone:
			pollDone = nil
			return err
		}
	}
}

// A listener handed to net/http has its own readers and needs no read-ahead.
func (s *Server) openConn(raw stdnet.Conn, events chan<- func(), workers *sync.WaitGroup) {
	s.acceptMu.Lock()
	if s.listenerClosed.Load() {
		_ = raw.Close()
		s.acceptMu.Unlock()
		return
	}
	s.connWG.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	c := &conn{Conn: raw, server: s, id: s.nextID.Add(1), ctx: ctx, cancel: cancel, changed: make(chan struct{})}
	if _, pass := s.handler.(*passthroughHandler); !pass {
		c.inbound = poller.NewRingBuffer(len(s.readBuf))
	}
	s.conns.Store(c.id, c)
	select {
	case <-s.stopping:
		s.acceptMu.Unlock()
		_ = c.Close()
		return
	default:
	}
	out, action := s.handler.OnOpen(c)
	if len(out) > 0 {
		if _, err := c.Write(out); err != nil {
			s.acceptMu.Unlock()
			c.closeWith(err)
			return
		}
	}
	s.acceptMu.Unlock()
	c.apply(action)
	if c.inbound != nil && !c.closed.Load() {
		workers.Go(func() { c.readLoop(events) })
	}
}

type conn struct {
	stdnet.Conn
	server   *Server
	id       int64
	ctx      context.Context
	cancel   context.CancelFunc
	closed   atomic.Bool
	readMu   sync.Mutex
	inbound  *poller.RingBuffer
	deadline time.Time
	changed  chan struct{}
}

func (c *conn) ID() int64                { return c.id }
func (c *conn) Context() context.Context { return c.ctx }
func (c *conn) Close() error             { c.closeWith(nil); return nil }

func (c *conn) closeWith(err error) {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	c.cancel()
	_ = c.Conn.Close()
	c.server.conns.Delete(c.id)
	c.server.handler.OnClose(c, err)
	c.server.connWG.Done()
}

func (c *conn) apply(action Action) {
	switch action {
	case ActionClose:
		_ = c.Close()
	case ActionShutdown:
		c.server.shutdown()
	}
}

func (c *conn) Read(p []byte) (int, error) {
	if c.inbound == nil {
		return c.Conn.Read(p)
	}
	if len(p) == 0 {
		return 0, nil
	}
	for {
		c.readMu.Lock()
		if c.closed.Load() {
			c.readMu.Unlock()
			return 0, stdnet.ErrClosed
		}
		if c.inbound.Len() > 0 {
			n := c.inbound.Read(p)
			c.notify()
			c.readMu.Unlock()
			return n, nil
		}
		deadline, changed := c.deadline, c.changed
		c.readMu.Unlock()
		var timeout <-chan time.Time
		var timer *time.Timer
		if !deadline.IsZero() {
			if !time.Now().Before(deadline) {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(time.Until(deadline))
			timeout = timer.C
		}
		select {
		case <-timeout:
		case <-changed:
		case <-c.ctx.Done():
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (c *conn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

func (c *conn) SetReadDeadline(t time.Time) error {
	if c.inbound == nil {
		return c.Conn.SetReadDeadline(t)
	}
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if c.closed.Load() {
		return stdnet.ErrClosed
	}
	c.deadline = t
	c.notify()
	return nil
}

// Broadcast under readMu so changes to deadlines also wake pending readers.
func (c *conn) notify() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// Read only as much as the consumer has room for. The acknowledgement keeps
// callbacks serialized even when one read is split across several callbacks.
func (c *conn) readLoop(events chan<- func()) {
	buf := make([]byte, min(c.inbound.Cap(), 32*1024))
	for !c.closed.Load() {
		c.readMu.Lock()
		room, changed := c.inbound.Cap()-c.inbound.Len(), c.changed
		c.readMu.Unlock()
		if room == 0 {
			select {
			case <-changed:
				continue
			case <-c.ctx.Done():
				return
			}
		}
		n, err := c.Conn.Read(buf[:min(room, len(buf))])
		if n > 0 {
			c.readMu.Lock()
			c.inbound.Write(buf[:n])
			c.notify()
			c.readMu.Unlock()
			if !c.traffic(events) {
				return
			}
		}
		if err != nil {
			c.closeWith(err)
			return
		}
	}
}

func (c *conn) traffic(events chan<- func()) bool {
	for {
		c.readMu.Lock()
		before := c.inbound.Len()
		c.readMu.Unlock()
		if before == 0 {
			return true
		}
		done := make(chan struct{})
		select {
		case events <- func() {
			if !c.closed.Load() {
				c.apply(c.server.handler.OnTraffic(c))
			}
			close(done)
		}:
		case <-c.ctx.Done():
			return false
		}
		select {
		case <-done:
		case <-c.ctx.Done():
			return false
		}
		c.readMu.Lock()
		remaining := c.inbound.Len()
		c.readMu.Unlock()
		if remaining == 0 || remaining == before {
			return true
		}
	}
}
