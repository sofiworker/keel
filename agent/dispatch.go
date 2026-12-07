package agent

import "context"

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
