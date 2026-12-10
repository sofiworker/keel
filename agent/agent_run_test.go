package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentRunOwnsSessionAndContext(t *testing.T) {
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	if agent.SessionID() != "" {
		t.Fatal("unexpected initial session")
	}
	if _, err := agent.Checkpoint(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := agent.Run(context.Background(), sourceMessages("first"), nil); err != nil {
		t.Fatal(err)
	}
	id := agent.SessionID()
	if id == "" || agent.session == nil || agent.context == nil {
		t.Fatal("agent has no execution state")
	}
	if err := agent.Run(context.Background(), sourceMessages("second"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(context.Background())
	if agent.SessionID() != id || len(checkpoint.Turns) != 2 || len(agent.context.state.Entries) != 4 {
		t.Fatal(checkpoint)
	}
	restored := newTestAgent(t, agent.binding.Client, WithStore(agent.store))
	if err := restored.RunWithSession(context.Background(), id, sourceMessages("third"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ = restored.Checkpoint(context.Background())
	if len(checkpoint.Turns) != 3 || restored.SessionID() != id {
		t.Fatal(checkpoint)
	}
}

func TestAgentRejectsConcurrentEntryPoints(t *testing.T) {
	started := make(chan struct{})
	agent := newTestAgent(t, ClientFunc(func(ctx context.Context, _ Request) (Response, error) {
		close(started)
		<-ctx.Done()
		return Response{}, ctx.Err()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, sourceMessages("active"), nil) }()
	<-started
	id := agent.SessionID()
	if err := agent.RunWithSession(context.Background(), "other", sourceMessages(), nil); !errors.Is(err, ErrSessionBusy) {
		t.Fatal(err)
	}
	if _, err := agent.Chat(context.Background(), Message{Role: User, Content: "other"}); !errors.Is(err, ErrSessionBusy) {
		t.Fatal(err)
	}
	if agent.SessionID() != id {
		t.Fatal("active session replaced")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestChatKeepsPersistentSession(t *testing.T) {
	tests := []struct {
		name       string
		runBefore  bool
		wantTurns  int
		wantReused bool
	}{
		{name: "after run", runBefore: true, wantTurns: 2, wantReused: true},
		{name: "before any run", runBefore: false, wantTurns: 1, wantReused: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
			if tt.runBefore {
				if err := agent.Run(ctx, sourceMessages("first"), nil); err != nil {
					t.Fatal(err)
				}
			}
			before := agent.SessionID()
			chat, err := agent.Chat(ctx, Message{Role: User, Content: "temporary"})
			if err != nil {
				t.Fatal(err)
			}
			if len(chat.Turns) != 1 || chat.ID == "" || chat.ID == before {
				t.Fatalf("chat checkpoint: %+v", chat)
			}
			if agent.SessionID() != before {
				t.Fatalf("session after chat = %q, want %q", agent.SessionID(), before)
			}
			if err := agent.Run(ctx, sourceMessages("second"), nil); err != nil {
				t.Fatal(err)
			}
			id := agent.SessionID()
			if tt.wantReused && id != before {
				t.Fatalf("session = %q, want %q", id, before)
			}
			stored, err := agent.store.Load(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if len(stored.Turns) != tt.wantTurns {
				t.Fatalf("stored turns = %d, want %d", len(stored.Turns), tt.wantTurns)
			}
			if _, err := agent.Events(ctx, 0, 100); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRunReopensQueueWithPendingInput(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	agent := newTestAgent(t, ClientFunc(func(ctx context.Context, request Request) (Response, error) {
		if request.Messages[len(request.Messages)-1].Content == "a" {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return Response{}, ctx.Err()
		}
		return final("ok"), nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, sourceMessages("a", "b", "c"), nil) }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := agent.Run(context.Background(), sourceMessages("d"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(context.Background())
	var got []string
	for _, turn := range checkpoint.Turns {
		got = append(got, turn.Messages[0].Content+":"+string(turn.Status))
	}
	want := []string{"a:interrupted", "b:completed", "c:completed", "d:completed"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("turns = %v, want %v", got, want)
	}
}

func TestUnknownModelIDDoesNotStopRun(t *testing.T) {
	ctx := context.Background()
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		_, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "bad"}, ModelID: "bogus"}})
		if !errors.Is(err, ErrModelBindingUnavailable) {
			t.Errorf("enqueue unknown model = %v, want %v", err, ErrModelBindingUnavailable)
		}
		_, err = input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "good"}}})
		return err
	})
	if err := agent.Run(ctx, source, nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(ctx)
	if len(checkpoint.Turns) != 1 || checkpoint.Turns[0].Status != Completed {
		t.Fatalf("turns: %+v", checkpoint.Turns)
	}
}

func TestStartTurnUnknownModelFailsOnlyItsTurn(t *testing.T) {
	ctx := context.Background()
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	var acked atomic.Int32
	// Bypass Enqueue validation to reach the loop's own guard.
	if _, err := agent.inputQueue.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "bad"}, ModelID: "bogus", Ack: func(context.Context) error { acked.Add(1); return nil }}}); err != nil {
		t.Fatal(err)
	}
	if err := agent.Run(ctx, sourceMessages("good"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(ctx)
	if len(checkpoint.Turns) != 2 || checkpoint.Turns[0].Status != Failed || checkpoint.Turns[1].Status != Completed {
		t.Fatalf("turns: %+v", checkpoint.Turns)
	}
	if checkpoint.Turns[0].Failure != ErrModelBindingUnavailable.Error() || acked.Load() != 1 {
		t.Fatalf("failed turn: %+v, acked %d", checkpoint.Turns[0], acked.Load())
	}
}

func TestPolicyChangeAfterApprovalDoesNotHaltRun(t *testing.T) {
	var calls, executions atomic.Int32
	set, _ := NewToolset(Spec{Definition: ToolDefinition{Name: "write", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) {
		executions.Add(1)
		return Output{Text: "written"}, nil
	}})
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		if calls.Add(1) == 1 {
			return call("write", "write-1", `{}`), nil
		}
		return final("done"), nil
	}), WithToolProvider(set), WithToolPolicy(ToolPolicy{Available: []string{"write"}, AlwaysLoaded: []string{"write"}, Default: Ask}))
	approvals := make(chan Event, 1)
	dispatch := DispatchFunc(func(_ context.Context, notice Notification) error {
		if notice.Event != nil && notice.Event.Kind == "ApprovalRequested" {
			approvals <- *notice.Event
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, sourceMessages("write"), dispatch) }()
	select {
	case event := <-approvals:
		// An unrelated policy update lands between the request and the decision.
		if err := agent.UpdateToolPolicy(ToolPolicy{Available: []string{"write"}, AlwaysLoaded: []string{"write"}, Default: Ask}); err != nil {
			t.Fatal(err)
		}
		if err := agent.ResolveApproval(ctx, ApprovalDecision{ID: event.Detail, Decision: Allow}); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := agent.Checkpoint(ctx)
	turn := checkpoint.Turns[0]
	execution := turn.Executions[0]
	if turn.Status != Completed || executions.Load() != 0 || execution.Status != "denied" {
		t.Fatalf("turn %s, executions %d, execution %+v", turn.Status, executions.Load(), execution)
	}
	if execution.Output == nil || execution.Output.Text != ErrApprovalStale.Error() || *execution.Approval.Decision != Allow {
		t.Fatalf("execution: %+v", execution)
	}
}
