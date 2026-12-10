package agent

import (
	"context"
	"io"
	"sync"
)

type Event struct {
	Seq       uint64
	SessionID string
	TurnID    string
	Kind      string
	Status    SessionStatus
	Message   *Message
	Detail    string
}
type Notification struct {
	Event *Event
	Delta *Delta
}
type Dispatch interface {
	Publish(context.Context, Notification) error
}
type DispatchFunc func(context.Context, Notification) error

func (f DispatchFunc) Publish(ctx context.Context, notification Notification) error {
	return f(ctx, notification)
}

// ChanDispatch forwards notifications into a buffered channel for simple pull-based consumers.
type ChanDispatch struct {
	ch chan Notification
}

// NewChanDispatch creates a ChanDispatch with the given channel capacity (minimum 1).
func NewChanDispatch(buffer int) *ChanDispatch {
	if buffer < 1 {
		buffer = 1
	}
	return &ChanDispatch{ch: make(chan Notification, buffer)}
}

// C returns the receive-only notification channel.
func (d *ChanDispatch) C() <-chan Notification {
	return d.ch
}

func (d *ChanDispatch) Publish(ctx context.Context, notification Notification) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case d.ch <- notification:
		return nil
	}
}

// Close closes the underlying notification channel after Agent.Run completes.
func (d *ChanDispatch) Close() {
	close(d.ch)
}

// notificationBuffer feeds the dispatcher without blocking the session loop.
// Events are always kept so consumers observe every committed state change;
// streaming deltas are bounded by limit and dropped while the dispatcher lags.
type notificationBuffer struct {
	mu      sync.Mutex
	items   []Notification
	deltas  int
	limit   int
	closed  bool
	changed chan struct{}
}

func newNotificationBuffer(limit int) *notificationBuffer {
	return &notificationBuffer{limit: max(limit, 1), changed: make(chan struct{})}
}

// push appends a notification and reports whether it was accepted.
func (b *notificationBuffer) push(notification Notification) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	if notification.Event == nil && notification.Delta != nil {
		if b.deltas >= b.limit {
			return false
		}
		b.deltas++
	}
	b.items = append(b.items, notification)
	b.signal()
	return true
}

// pop returns the oldest notification, waiting until one is available.
// It returns io.EOF once the buffer is closed and empty.
func (b *notificationBuffer) pop(ctx context.Context) (Notification, error) {
	for {
		b.mu.Lock()
		if len(b.items) > 0 {
			notification := b.items[0]
			b.items[0] = Notification{}
			b.items = b.items[1:]
			if notification.Event == nil && notification.Delta != nil {
				b.deltas--
			}
			b.mu.Unlock()
			return notification, nil
		}
		if b.closed {
			b.mu.Unlock()
			return Notification{}, io.EOF
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return Notification{}, ctx.Err()
		case <-changed:
		}
	}
}

// close stops accepting notifications; pending ones can still be popped.
func (b *notificationBuffer) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		b.signal()
	}
}

func (b *notificationBuffer) signal() {
	close(b.changed)
	b.changed = make(chan struct{})
}
