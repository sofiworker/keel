//go:build windows || aix || solaris

package poller

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"
)

// pollEngine uses WSAPoll on Windows and poll(2) on AIX and Solaris. A
// dedicated descriptor interrupts a blocking wait for changes and posted work.
// Entries are immutable so a recycled descriptor never inherits stale events.
type pollEngine struct {
	mu                       sync.Mutex
	entries                  map[int]*entry
	tasks                    []func()
	wakeR, wakeW             int
	timeout                  int
	polling, waiting, closed bool
}

// NewEngine creates a readiness engine. On Windows fd is a Winsock SOCKET.
func NewEngine(opts ...EngineOption) (EventEngine, error) {
	cfg := engineConfig{pollInterval: -1}
	for _, opt := range opts {
		opt(&cfg)
	}
	r, w, err := newWakePair()
	if err != nil {
		return nil, fmt.Errorf("gpoller: create wake descriptor: %w", err)
	}
	timeout := -1
	if d := cfg.pollInterval; d >= 0 {
		ms := d.Milliseconds()
		if d%time.Millisecond != 0 {
			ms++
		}
		timeout = int(min(ms, math.MaxInt32))
	}
	return &pollEngine{entries: make(map[int]*entry), wakeR: r, wakeW: w, timeout: timeout}, nil
}

func (e *pollEngine) AddRead(fd int, h Handler) error  { return e.add(fd, true, h) }
func (e *pollEngine) AddWrite(fd int, h Handler) error { return e.add(fd, false, h) }

func (e *pollEngine) add(fd int, read bool, h Handler) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if err := setNonblock(fd); err != nil {
		return fmt.Errorf("gpoller: nonblocking fd %d: %w", fd, err)
	}
	next := entry{fd: fd}
	if prev := e.entries[fd]; prev != nil {
		next = *prev
	}
	if read {
		next.read, next.readH = true, h
	} else {
		next.write, next.writeH = true, h
	}
	if err := e.interrupt(); err != nil {
		return err
	}
	e.entries[fd] = &next
	return nil
}

func (e *pollEngine) Mod(fd int, read, write bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	prev := e.entries[fd]
	if prev == nil {
		return ErrNotRegistered
	}
	next := *prev
	next.read, next.write = read, write
	if err := e.interrupt(); err != nil {
		return err
	}
	e.entries[fd] = &next
	return nil
}

func (e *pollEngine) Delete(fd int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.entries, fd)
	return e.interrupt()
}

func (e *pollEngine) Wake(fn func()) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if err := e.interrupt(); err != nil {
		return err
	}
	if fn != nil {
		e.tasks = append(e.tasks, fn)
	}
	return nil
}

// interrupt is called with mu held. Coalesce notifications until Poll has
// consumed the wake byte and taken a fresh snapshot.
func (e *pollEngine) interrupt() error {
	if !e.waiting {
		return nil
	}
	if _, err := descriptorIO(e.wakeW, []byte{1}, true); err != nil && !wouldBlock(err) {
		return fmt.Errorf("gpoller: wake: %w", err)
	}
	e.waiting = false
	return nil
}

func (e *pollEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	if !e.polling {
		closeWakePair(e.wakeR, e.wakeW)
		return nil
	}
	return e.interrupt()
}

func (e *pollEngine) Poll() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	if e.polling {
		e.mu.Unlock()
		return fmt.Errorf("gpoller: Poll already running")
	}
	e.polling = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.closed, e.waiting = true, false
		closeWakePair(e.wakeR, e.wakeW)
		e.mu.Unlock()
	}()

	var fds []pollFD
	var entries []*entry
	for {
		e.mu.Lock()
		tasks, closed := e.tasks, e.closed
		e.tasks = nil
		e.mu.Unlock()
		for _, task := range tasks {
			task()
		}
		if closed {
			return nil
		}

		e.mu.Lock()
		if e.closed || len(e.tasks) > 0 {
			e.mu.Unlock()
			continue
		}
		fds = append(fds[:0], pollFD{Fd: pollHandle(e.wakeR), Events: pollIn})
		clear(entries)
		entries = entries[:0]
		for _, ent := range e.entries {
			desc := pollFD{Fd: pollHandle(ent.fd)}
			if ent.read {
				desc.Events |= pollIn
			}
			if ent.write {
				desc.Events |= pollOut
			}
			if desc.Events == 0 {
				continue
			}
			fds = append(fds, desc)
			entries = append(entries, ent)
		}
		e.waiting = e.timeout != 0
		e.mu.Unlock()
		n, err := waitDescriptors(fds, e.timeout)
		e.mu.Lock()
		e.waiting = false
		e.mu.Unlock()
		if err != nil {
			return fmt.Errorf("gpoller: poll: %w", err)
		}
		if n == 0 {
			if e.timeout == 0 {
				runtime.Gosched()
			}
			continue
		}
		if fds[0].Revents != 0 {
			if _, err := descriptorIO(e.wakeR, make([]byte, 64), false); err != nil && !wouldBlock(err) {
				return fmt.Errorf("gpoller: drain wake: %w", err)
			}
		}
		for i, ent := range entries {
			flags := uint16(fds[i+1].Revents)
			if flags == 0 {
				continue
			}
			e.mu.Lock()
			valid := !e.closed && e.entries[ent.fd] == ent
			e.mu.Unlock()
			if !valid {
				continue
			}
			ev := Event{FD: ent.fd, Readable: flags&pollIn != 0, Writable: flags&pollOut != 0, Hup: flags&pollHup != 0}
			if flags&pollError != 0 {
				ev.Err = fmt.Errorf("gpoller: fd %d: poll flags %#x", ent.fd, flags)
			}
			ent.dispatch(ev)
		}
	}
}
