package core2

import (
	"context"
	"encoding/json"
)

type Measurement struct {
	InputTokens int64
	Known       bool
	Estimated   bool
	CounterID   string
}

type Counter interface {
	Count(context.Context, Request) (Measurement, error)
}
type CounterFunc func(context.Context, Request) (Measurement, error)

func (f CounterFunc) Count(ctx context.Context, request Request) (Measurement, error) {
	return f(ctx, request)
}

// Token is a conservative byte estimate for text/JSON requests. Model adapters
// should supply a model-specific Counter for exact or media-aware accounting.
type Token struct{}

func (Token) Count(ctx context.Context, request Request) (Measurement, error) {
	if err := ctx.Err(); err != nil {
		return Measurement{}, err
	}
	data, err := json.Marshal(request)
	if err != nil {
		return Measurement{}, err
	}
	tokens := int64(len(data))
	if request.Continuation != nil {
		if request.Continuation.InputTokens == nil {
			return Measurement{Estimated: true, CounterID: "json-bytes"}, nil
		}
		tokens += *request.Continuation.InputTokens
	}
	return Measurement{InputTokens: tokens, Known: true, Estimated: true, CounterID: "json-bytes"}, nil
}
