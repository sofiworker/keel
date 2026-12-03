package core2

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
