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

type createOnceStore struct {
	Store
	failed bool
}

var errTransientCreate = errors.New("transient create failure")

func (s *createOnceStore) Create(ctx context.Context, checkpoint SessionRecord) error {
	if !s.failed {
		s.failed = true
		return errTransientCreate
	}
	return s.Store.Create(ctx, checkpoint)
}

func TestCreateFailureDoesNotBindSession(t *testing.T) {
	store := &createOnceStore{Store: NewMemoryStore()}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }), WithStore(store))
	ctx := context.Background()
	if err := agent.Run(ctx, sourceMessages("first"), nil); !errors.Is(err, errTransientCreate) {
		t.Fatalf("first Run error = %v", err)
	}
	if agent.SessionID() != "" {
		t.Fatalf("session was selected after failed create: %q", agent.SessionID())
	}
	if _, err := agent.Checkpoint(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Checkpoint after failed create = %v", err)
	}
	if err := agent.Run(ctx, sourceMessages("second"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := agent.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(checkpoint.Turns) != 1 || checkpoint.Turns[0].Messages[0].Content != "second" {
		t.Fatalf("checkpoint after retry: %+v", checkpoint)
	}
}

func TestNewSessionCreateFailureDoesNotBindSession(t *testing.T) {
	store := &createOnceStore{Store: NewMemoryStore()}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		return final("ok"), nil
	}), WithStore(store))
	ctx := context.Background()
	if _, err := agent.NewSession(ctx); !errors.Is(err, errTransientCreate) {
		t.Fatalf("NewSession error = %v", err)
	}
	if agent.SessionID() != "" {
		t.Fatalf("session was selected after failed create: %q", agent.SessionID())
	}
	if _, err := agent.Checkpoint(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Checkpoint after failed create = %v", err)
	}
	if err := agent.Run(ctx, sourceMessages("retry"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := agent.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(checkpoint.Turns) != 1 || checkpoint.Turns[0].Messages[0].Content != "retry" {
		t.Fatalf("checkpoint after retry: %+v", checkpoint)
	}
}

func TestRunWithSessionKeepsQueuesIsolated(t *testing.T) {
	store := NewMemoryStore()
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var first sync.Once
	agent := newTestAgent(t, ClientFunc(func(ctx context.Context, request Request) (Response, error) {
		if request.Messages[len(request.Messages)-1].Content == "A-now" {
			first.Do(func() { close(started) })
			<-ctx.Done()
			return Response{}, ctx.Err()
		}
		return final("ok"), nil
	}), WithStore(store))
	aID, err := agent.NewSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	bID, err := agent.NewSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		_, err := input.EnqueueBatch(ctx, []QueuedMessage{
			{ID: "a-now", Value: InputMessage{Message: Message{Role: User, Content: "A-now"}}},
			{ID: "a-pending", Value: InputMessage{Message: Message{Role: User, Content: "A-pending"}}},
		})
		return err
	})
	runDone := make(chan error, 1)
	go func() { runDone <- agent.RunWithSession(ctx, aID, source, nil) }()
	<-started
	cancel()
	if err := <-runDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := agent.RunWithSession(context.Background(), bID, PromptsSource("B-now"), nil); err != nil {
		t.Fatal(err)
	}
	bCheckpoint, err := store.Load(context.Background(), bID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bCheckpoint.Turns) != 1 || bCheckpoint.Turns[0].Messages[0].Content != "B-now" {
		t.Fatalf("messages leaked into B: %+v", bCheckpoint.Turns)
	}
	if err := agent.RunWithSession(context.Background(), aID, PromptsSource(), nil); err != nil {
		t.Fatal(err)
	}
	aCheckpoint, err := store.Load(context.Background(), aID)
	if err != nil {
		t.Fatal(err)
	}
	if len(aCheckpoint.Turns) != 2 || aCheckpoint.Turns[1].Messages[0].Content != "A-pending" {
		t.Fatalf("pending message was not retained by A: %+v", aCheckpoint.Turns)
	}
}

func TestInputWriterStaysBoundToItsSession(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		return final("ok"), nil
	}), WithStore(store))
	aID, err := agent.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writers := make(chan InputWriter, 1)
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		writers <- input
		_, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "A"}}})
		return err
	})
	if err := agent.RunWithSession(ctx, aID, source, nil); err != nil {
		t.Fatal(err)
	}
	retainedWriter := <-writers
	bID, err := agent.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := retainedWriter.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "late A"}}}); !errors.Is(err, ErrClosed) {
		t.Fatalf("retained writer enqueue = %v, want %v", err, ErrClosed)
	}
	if err := agent.RunWithSession(ctx, bID, PromptsSource("B"), nil); err != nil {
		t.Fatal(err)
	}
	bCheckpoint, err := store.Load(ctx, bID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bCheckpoint.Turns) != 1 || bCheckpoint.Turns[0].Messages[0].Content != "B" {
		t.Fatalf("stale writer reached B: %+v", bCheckpoint.Turns)
	}
}

func TestInputWriterExpiresWhenSourceReturns(t *testing.T) {
	ctx := context.Background()
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		return final("ok"), nil
	}))
	writers := make(chan InputWriter, 1)
	if err := agent.Run(ctx, SourceFunc(func(_ context.Context, input InputWriter) error {
		writers <- input
		return nil
	}), nil); err != nil {
		t.Fatal(err)
	}
	retainedWriter := <-writers
	if err := agent.Run(ctx, SourceFunc(func(ctx context.Context, input InputWriter) error {
		if _, err := retainedWriter.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "late"}}}); !errors.Is(err, ErrClosed) {
			t.Errorf("retained writer enqueue = %v, want %v", err, ErrClosed)
		}
		_, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "current"}}})
		return err
	}), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := agent.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(checkpoint.Turns) != 1 || checkpoint.Turns[0].Messages[0].Content != "current" {
		t.Fatalf("late input reached the next Run: %+v", checkpoint.Turns)
	}
}

func TestNewSessionAcceptsOptions(t *testing.T) {
	client := ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil })
	agent := newTestAgent(t, client, WithModels(Binding{Model: Model{ID: "other", Revision: "1"}, Client: client}))
	id, err := agent.NewSession(context.Background(), WithSessionModel("other"))
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := agent.Checkpoint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id != checkpoint.ID || checkpoint.ModelID != "other" {
		t.Fatalf("new session: id=%q checkpoint=%+v", id, checkpoint)
	}
}

func TestModelTerminalReasonsArePersisted(t *testing.T) {
	for _, test := range []struct {
		name    string
		reason  FinishReason
		message Message
		want    error
	}{
		{name: "length", reason: FinishLength, message: Message{Role: Assistant, Content: "partial"}, want: ErrModelLength},
		{name: "filtered", reason: FinishFiltered, want: ErrModelFiltered},
	} {
		t.Run(test.name, func(t *testing.T) {
			agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
				return Response{
					Message:      test.message,
					FinishReason: test.reason,
					ActualModel:  "provider-model",
					Usage:        &Usage{Input: 3, Output: 2},
				}, nil
			}))
			if err := agent.Run(context.Background(), sourceMessages("question"), nil); err != nil {
				t.Fatal(err)
			}
			checkpoint, err := agent.Checkpoint(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			turn := checkpoint.Turns[0]
			call := turn.ModelCalls[0]
			if turn.Status != Failed || turn.Failure != test.want.Error() {
				t.Fatalf("turn = %+v", turn)
			}
			if call.FinishReason != test.reason || call.ActualModel != "provider-model" || call.Usage == nil || call.Usage.Output != 2 {
				t.Fatalf("call = %+v", call)
			}
		})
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
	if _, err := agent.NewSession(context.Background()); !errors.Is(err, ErrSessionBusy) {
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
