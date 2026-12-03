package core2

import "context"

type Client interface {
	Generate(context.Context, Request) (Response, error)
}

type ClientFunc func(context.Context, Request) (Response, error)

func (f ClientFunc) Generate(ctx context.Context, request Request) (Response, error) {
	return f(ctx, request)
}

type StreamClient interface {
	Stream(context.Context, Request) (Stream, error)
}

type Stream interface {
	Next(context.Context) (Delta, error)
	Close() error
}

// A stream ends with one complete Response. Partial arguments are never executed.
type Delta struct {
	TurnID      string
	ModelCallID string
	Offset      int64
	Content     string
	Response    *Response
}
