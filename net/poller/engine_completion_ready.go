//go:build windows || darwin || freebsd || netbsd || openbsd || dragonfly || aix || solaris

package poller

import (
	"context"
	"fmt"
	"slices"
	"sync"
)

// The Poll goroutine owns both maps. Posting submissions and cancellations
// through Wake keeps callbacks ordered and avoids one goroutine per operation.
type readyCompletion struct {
	engine  EventEngine
	mu      sync.Mutex
	nextID  uint64
	closed  bool
	done    chan struct{}
	pollErr error
	pending map[uint64]*pendingIO
	queues  map[int]*ioQueues
}

type pendingIO struct {
	id uint64
	op Op
	cb func(Result)
}

type ioQueues struct{ read, write []*pendingIO }

// NewCompletionEngine runs nonblocking operations on the platform readiness
// backend. Windows accepts Winsock sockets. BSD also supports pipes.
func NewCompletionEngine() (CompletionEngine, error) {
	engine, err := NewEngine()
	if err != nil {
		return nil, err
	}
	c := &readyCompletion{engine: engine, done: make(chan struct{}), pending: make(map[uint64]*pendingIO), queues: make(map[int]*ioQueues)}
	go func() {
		c.pollErr = engine.Poll()
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		for _, p := range c.pending {
			c.finish(p, Result{Err: ErrClosed})
		}
		c.queues = nil
		close(c.done)
	}()
	return c, nil
}

func (c *readyCompletion) Submit(op Op, cb func(Result)) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, ErrClosed
	}
	if op.Kind != OpRead && op.Kind != OpWrite && op.Kind != OpTimeout {
		return 0, fmt.Errorf("gpoller: op kind %d: %w", op.Kind, ErrNotSupported)
	}
	c.nextID++
	p := &pendingIO{id: c.nextID, op: op, cb: cb}
	if err := c.engine.Wake(func() { c.enqueue(p) }); err != nil {
		return 0, err
	}
	return p.id, nil
}

func (c *readyCompletion) enqueue(p *pendingIO) {
	if p.op.Kind == OpTimeout || len(p.op.Buf) == 0 {
		c.finish(p, Result{})
		return
	}
	fd := p.op.FD
	q := c.queues[fd]
	if q == nil {
		q = &ioQueues{}
		c.queues[fd] = q
	}
	list, add := &q.read, c.engine.AddRead
	write := p.op.Kind == OpWrite
	if write {
		list, add = &q.write, c.engine.AddWrite
	}
	if len(*list) == 0 {
		if err := add(fd, func(ev Event) { c.ready(ev, write) }); err != nil {
			c.update(fd, q)
			c.finish(p, Result{Err: err})
			return
		}
	}
	c.pending[p.id] = p
	*list = append(*list, p)
}

func (c *readyCompletion) ready(ev Event, write bool) {
	q := c.queues[ev.FD]
	if q == nil {
		return
	}
	list := &q.read
	if write {
		list = &q.write
	}
	for len(*list) > 0 {
		p := (*list)[0]
		n, err := descriptorIO(ev.FD, p.op.Buf, write)
		if wouldBlock(err) {
			if ev.Err == nil {
				break
			}
			err = ev.Err
		}
		(*list)[0] = nil
		*list = (*list)[1:]
		c.finish(p, Result{N: n, Err: err})
	}
	if len(*list) == 0 {
		c.update(ev.FD, q)
	}
}

func (c *readyCompletion) update(fd int, q *ioQueues) {
	read, write := len(q.read) != 0, len(q.write) != 0
	if !read && !write {
		_ = c.engine.Delete(fd)
		delete(c.queues, fd)
		return
	}
	if err := c.engine.Mod(fd, read, write); err != nil {
		_ = c.engine.Delete(fd)
		delete(c.queues, fd)
		for _, p := range q.read {
			c.finish(p, Result{Err: err})
		}
		for _, p := range q.write {
			c.finish(p, Result{Err: err})
		}
	}
}

func (c *readyCompletion) finish(p *pendingIO, result Result) {
	delete(c.pending, p.id)
	if p.cb != nil {
		p.cb(result)
	}
}

func (c *readyCompletion) Cancel(id uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	return c.engine.Wake(func() {
		p := c.pending[id]
		if p == nil {
			return
		}
		q := c.queues[p.op.FD]
		list := &q.read
		if p.op.Kind == OpWrite {
			list = &q.write
		}
		i := slices.Index(*list, p)
		*list = slices.Delete(*list, i, i+1)
		c.update(p.op.FD, q)
		c.finish(p, Result{Err: context.Canceled})
	})
}

func (c *readyCompletion) Close() error {
	c.mu.Lock()
	if !c.closed {
		if err := c.engine.Wake(func() { _ = c.engine.Close() }); err != nil {
			c.mu.Unlock()
			return err
		}
		c.closed = true
	}
	c.mu.Unlock()
	<-c.done
	return c.pollErr
}
