package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadArtifactBadArgumentsReturnToolError(t *testing.T) {
	tests := []struct {
		name string
		args func(id string) string
	}{
		{name: "zero limit", args: func(id string) string { return fmt.Sprintf(`{"id":%q,"offset":0,"limit":0}`, id) }},
		{name: "limit too large", args: func(id string) string { return fmt.Sprintf(`{"id":%q,"offset":0,"limit":2000000}`, id) }},
		{name: "negative offset", args: func(id string) string { return fmt.Sprintf(`{"id":%q,"offset":-1,"limit":8}`, id) }},
		{name: "wrong type", args: func(id string) string { return fmt.Sprintf(`{"id":%q,"offset":"x","limit":8}`, id) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			var reply Message
			agent := newTestAgent(t, ClientFunc(func(_ context.Context, request Request) (Response, error) {
				if calls.Add(1) == 1 {
					refs := request.Messages[0].References
					if len(refs) == 0 {
						return Response{}, errors.New("input was not offloaded")
					}
					return call(ReadArtifact, "read-1", tt.args(refs[0].ID)), nil
				}
				reply = request.Messages[len(request.Messages)-1]
				return final("done"), nil
			}), WithOffload(NewMemoryArtifactStore(), 16))
			checkpoint := runSession(t, agent, sourceMessages(strings.Repeat("x", 64)), nil)
			turn := checkpoint.Turns[0]
			if turn.Status != Completed || calls.Load() != 2 {
				t.Fatalf("turn %s (%s), calls %d", turn.Status, turn.Failure, calls.Load())
			}
			if reply.ReplyTo != "read-1" || !reply.IsError || turn.Executions[0].Status != "completed" {
				t.Fatalf("reply %+v, execution %+v", reply, turn.Executions[0])
			}
		})
	}
}

func TestLargeInputWithoutToolSupportIsNotOffloaded(t *testing.T) {
	var seen Request
	binding := Binding{Model: Model{ID: "plain", Revision: "1"}, Client: ClientFunc(func(_ context.Context, request Request) (Response, error) {
		seen = request
		return final("ok"), nil
	}), Counter: textCounter()}
	agent, err := NewAgent(binding, WithPrompt(StaticPrompt("system")))
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("x", 40<<10)
	checkpoint, err := agent.Chat(context.Background(), Message{Role: User, Content: large})
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint.Turns[0].Status != Completed {
		t.Fatalf("turn %s: %s", checkpoint.Turns[0].Status, checkpoint.Turns[0].Failure)
	}
	if len(seen.Tools) != 0 || len(seen.Messages) != 1 || seen.Messages[0].Content != large {
		t.Fatalf("tools %v, messages %d", seen.Tools, len(seen.Messages))
	}
}

func TestEnqueueDoesNotMutateCallerParts(t *testing.T) {
	const url = "data:image/png;base64,cG5n"
	parts := []Part{ImageURLPart(url, "")}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	runSession(t, agent, SourceFunc(func(ctx context.Context, input InputWriter) error {
		_, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Parts: parts}}})
		return err
	}), nil)
	if parts[0].URL != url || len(parts[0].Data) != 0 || parts[0].MediaType != "" {
		t.Fatalf("caller part mutated: %+v", parts[0])
	}
}

func TestReplacePendingNormalizesAndUpdatesDigest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return final("ok"), nil
	}))
	original := Message{Role: User, Content: "original"}
	replacement := Message{Role: User, Parts: []Part{TextPart("look"), ImageURLPart("data:image/png;base64,cG5n", "")}}
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		defer close(release)
		if _, err := input.Enqueue(ctx, QueuedMessage{ID: "first", Value: InputMessage{Message: Message{Role: User, Content: "first"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		if _, err := input.Enqueue(ctx, QueuedMessage{ID: "edit", Value: InputMessage{Message: original}}); err != nil {
			return err
		}
		if err := agent.ReplacePending(ctx, "edit", Message{Role: User, Parts: []Part{{Kind: ""}}}); !errors.Is(err, ErrInput) {
			return fmt.Errorf("invalid replacement: got %v, want %v", err, ErrInput)
		}
		if err := agent.ReplacePending(ctx, "edit", replacement); err != nil {
			return err
		}
		if _, err := input.Enqueue(ctx, QueuedMessage{ID: "edit", Value: InputMessage{Message: replacement}}); err != nil {
			return fmt.Errorf("redeliver replacement: %w", err)
		}
		if _, err := input.Enqueue(ctx, QueuedMessage{ID: "edit", Value: InputMessage{Message: original}}); !errors.Is(err, ErrConflict) {
			return fmt.Errorf("redeliver original: got %v, want %v", err, ErrConflict)
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := agent.Run(ctx, source, nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(ctx)
	if len(checkpoint.Turns) != 2 {
		t.Fatalf("turns: %+v", checkpoint.Turns)
	}
	part := checkpoint.Turns[1].Messages[0].Parts[1]
	if part.URL != "" || string(part.Data) != "png" || part.MediaType != "image/png" {
		t.Fatalf("replacement part not normalized: %+v", part)
	}
}

type lagStream struct {
	index int
	total int
}

func (s *lagStream) Next(context.Context) (Delta, error) {
	s.index++
	if s.index > s.total {
		response := final("done")
		return Delta{Response: &response}, nil
	}
	return Delta{Content: "x"}, nil
}
func (*lagStream) Close() error { return nil }

type lagClient struct{ total int }

func (lagClient) Generate(context.Context, Request) (Response, error) {
	return Response{}, ErrUnsupportedCapability
}
func (c lagClient) Stream(context.Context, Request) (Stream, error) {
	return &lagStream{total: c.total}, nil
}

// waitLoopDone blocks until the agent's current Run loop has stopped
// publishing, which happens before close(done).
func waitLoopDone(ctx context.Context, agent *Agent) {
	for {
		agent.mu.RLock()
		done := agent.done
		agent.mu.RUnlock()
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
			}
			return
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
}

func TestSlowDispatchKeepsEvents(t *testing.T) {
	limits := DefaultLimits()
	limits.QueueCapacity = 4
	agent := newTestAgent(t, lagClient{total: 200}, WithStreaming(true), WithLimits(limits))
	// The consumer stays blocked until every notification has been published.
	gate := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		waitLoopDone(ctx, agent)
		close(gate)
	}()
	var mu sync.Mutex
	var kinds []string
	deltas := 0
	dispatch := DispatchFunc(func(ctx context.Context, n Notification) error {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		if n.Event != nil {
			kinds = append(kinds, n.Event.Kind)
		}
		if n.Delta != nil {
			deltas++
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := agent.Run(ctx, sourceMessages("hi"), dispatch)
	if !errors.Is(err, ErrDispatchLagged) {
		t.Fatalf("Run error = %v, want %v", err, ErrDispatchLagged)
	}
	checkpoint, _ := agent.Checkpoint(ctx)
	mu.Lock()
	defer mu.Unlock()
	if uint64(len(kinds)) != checkpoint.EventSeq || kinds[len(kinds)-1] != "TurnFinished" {
		t.Fatalf("events %v, want %d ending in TurnFinished", kinds, checkpoint.EventSeq)
	}
	if deltas == 0 || deltas >= 200 {
		t.Fatalf("deltas delivered = %d, want some dropped", deltas)
	}
}
