package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

func TestPendingControlsAndAcknowledgement(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls, acks atomic.Int32
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return final("ok"), nil
	}))
	session, err := agent.initializeSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		if _, err := input.Enqueue(ctx, QueuedMessage{ID: "first", Value: InputMessage{Message: Message{Role: User, Content: "first"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		for _, key := range []string{"edit", "cancel"} {
			if _, err := input.Enqueue(ctx, QueuedMessage{ID: key, Value: InputMessage{Message: Message{Role: User, Content: key}, Ack: func(context.Context) error { acks.Add(1); return nil }}}); err != nil {
				return err
			}
		}
		if err := session.ReplacePending(ctx, "edit", Message{Role: User, Content: "changed"}); err != nil {
			return err
		}
		if err := session.CancelPending(ctx, "cancel"); err != nil {
			return err
		}
		close(release)
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := session.Run(ctx, source, nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(ctx)
	if len(checkpoint.Turns) != 2 || checkpoint.Turns[1].Messages[0].Content != "changed" || acks.Load() != 2 {
		t.Fatal(checkpoint, acks.Load())
	}
}

func TestSourceDuplicateID(t *testing.T) {
	var calls, acks atomic.Int32
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { calls.Add(1); return final("ok"), nil }))
	checkpoint := runSession(t, agent, SourceFunc(func(ctx context.Context, input InputWriter) error {
		for range 2 {
			if _, err := input.Enqueue(ctx, QueuedMessage{ID: "same", Value: InputMessage{Message: Message{Role: User, Content: "message"}, Ack: func(context.Context) error { acks.Add(1); return nil }}}); err != nil {
				return err
			}
		}
		return nil
	}), nil)
	if len(checkpoint.Turns) != 1 || calls.Load() != 1 || acks.Load() != 2 {
		t.Fatal(checkpoint, calls.Load(), acks.Load())
	}
}

func TestDeferredToolResult(t *testing.T) {
	var calls atomic.Int32
	set, _ := NewToolset(Spec{Definition: ToolDefinition{Name: "external", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) {
		return Output{Deferred: true}, nil
	}})
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		if calls.Add(1) == 1 {
			return call("external", "external-call", `{}`), nil
		}
		return final("done"), nil
	}), WithToolProvider(set), WithToolPolicy(ToolPolicy{Available: []string{"external"}, AlwaysLoaded: []string{"external"}, Default: Allow}))
	session, _ := agent.initializeSession(context.Background())
	waiting := make(chan struct{}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- session.Run(ctx, sourceMessages("start"), DispatchFunc(func(_ context.Context, n Notification) error {
			if n.Event != nil && n.Event.Kind == "ToolWaiting" {
				waiting <- struct{}{}
			}
			return nil
		}))
	}()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkpoint, _ := session.Checkpoint(ctx)
	turn := checkpoint.Turns[0]
	if checkpoint.Status().Phase != SessionWaitingToolResult {
		t.Fatal(checkpoint)
	}
	if err := session.ReportToolResult(ctx, ToolReport{TurnID: turn.ID, CallID: turn.Executions[0].Call.ID, ExecutionID: turn.Executions[0].ID, Output: Output{Text: "external done"}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestToolReportAfterTerminalTurn(t *testing.T) {
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) {
		return final("done"), nil
	}))
	turn := Turn{ID: "turn", Status: Failed, Executions: []ToolExecution{
		{ID: "known", Status: "completed", Output: &Output{Text: "result"}},
		{ID: "late", Call: ToolCall{ID: "call"}, Status: "unknown", Output: &Output{Text: ErrExecutionUnknown.Error(), IsError: true}},
	}}
	state := Checkpoint{Turns: []Turn{clone(turn)}}
	loop := newAgentLoop(agent.bindSession(state, true), state, t.Context())
	for _, id := range []string{"known", "late"} {
		report := ToolReport{TurnID: turn.ID, ExecutionID: id, Output: Output{Text: "result"}}
		for range 2 {
			if err := loop.report(report); err != nil {
				t.Fatalf("report %s: %v", id, err)
			}
		}
		report.Output.Text = "different"
		if err := loop.report(report); !errors.Is(err, ErrConflict) {
			t.Fatalf("conflicting report %s: got %v, want ErrConflict", id, err)
		}
	}
	if len(loop.state.Reports) != 1 || loop.state.Reports[0].ExecutionID != "late" || loop.state.Reports[0].CallID != "call" {
		t.Fatalf("reconciled reports = %+v", loop.state.Reports)
	}
	if !sameJSON(loop.state.Turns[0], turn) {
		t.Fatal("late result changed the terminal turn")
	}
}

func TestRunCancellationSavesInterruptedTurn(t *testing.T) {
	started := make(chan struct{})
	agent := newTestAgent(t, ClientFunc(func(ctx context.Context, _ Request) (Response, error) {
		close(started)
		<-ctx.Done()
		return Response{}, ctx.Err()
	}))
	session, _ := agent.initializeSession(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- session.Run(ctx, sourceMessages("start"), nil) }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	checkpoint, err := session.Checkpoint(context.Background())
	if err != nil || checkpoint.Turns[0].Status != Interrupted || checkpoint.ActiveTurnID != "" {
		t.Fatal(checkpoint, err)
	}
}

type testStreamClient struct{}

func (testStreamClient) Generate(context.Context, Request) (Response, error) {
	return Response{}, ErrUnsupportedCapability
}
func (testStreamClient) Stream(context.Context, Request) (Stream, error) { return &testStream{}, nil }

type testStream struct{ index int }

func (s *testStream) Next(context.Context) (Delta, error) {
	s.index++
	switch s.index {
	case 1:
		return Delta{Content: "hello"}, nil
	case 2:
		return Delta{Content: " world"}, nil
	case 3:
		response := final("hello world")
		return Delta{Response: &response}, nil
	default:
		return Delta{}, io.EOF
	}
}
func (*testStream) Close() error { return nil }
func TestStreamingDispatch(t *testing.T) {
	agent := newTestAgent(t, testStreamClient{}, WithStreaming(true))
	var deltas []Delta
	checkpoint := runSession(t, agent, sourceMessages("hi"), DispatchFunc(func(_ context.Context, n Notification) error {
		if n.Delta != nil {
			deltas = append(deltas, *n.Delta)
		}
		return nil
	}))
	if checkpoint.Turns[0].Status != Completed || len(deltas) != 2 || deltas[1].Offset != 5 || deltas[0].ModelCallID == "" {
		t.Fatal(checkpoint, deltas)
	}
}

func TestOpenSessionRestoresApprovalWithoutReplayingTool(t *testing.T) {
	var executions atomic.Int32
	set, _ := NewToolset(Spec{Definition: ToolDefinition{Name: "write", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) {
		executions.Add(1)
		return Output{Text: "done"}, nil
	}})
	store := NewMemoryStore()
	policy := ToolPolicy{Available: []string{"write"}, AlwaysLoaded: []string{"write"}, Default: Ask}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("restored"), nil }), WithStore(store), WithToolProvider(set), WithToolPolicy(policy))
	toolCall := ToolCall{ID: "tool-call", Name: "write", Arguments: `{}`}
	prompt := SystemPrompt{Content: "saved"}
	initial := Checkpoint{ID: "saved", ModelID: "main", ModelRevision: "1", ActiveTurnID: "turn", Context: ContextState{Entries: []ContextEntry{{ID: "user", TurnID: "turn", Messages: []Message{{ID: "user", Role: User, Content: "write"}}}}}, Turns: []Turn{{ID: "turn", InputID: "input", ModelID: "main", ModelRevision: "1", Status: WaitingApproval, Prompt: &prompt, Messages: []Message{{ID: "user", Role: User, Content: "write"}, {ID: "assistant", Role: Assistant, Calls: []ToolCall{toolCall}}}, ModelCalls: []ModelCall{{ID: "model", Status: "completed"}}, Executions: []ToolExecution{{ID: "execution", Call: toolCall, ToolVersion: "1", ModelCallID: "model", Status: "waiting_approval", Approval: &Approval{ID: "approval", Expires: time.Now().Add(time.Minute), PolicyRevision: agent.toolPolicy().Revision}}}}}}
	if err := store.Create(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	session, err := agent.loadSession(context.Background(), "saved")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- session.Run(ctx, sourceMessages(), DispatchFunc(func(_ context.Context, n Notification) error {
			if n.Event != nil && n.Event.Kind == "SessionRestored" {
				ready <- struct{}{}
			}
			return nil
		}))
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if executions.Load() != 0 {
		t.Fatal("replayed")
	}
	if err := session.ResolveApproval(ctx, ApprovalDecision{ID: "approval", Decision: Allow}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(ctx)
	if executions.Load() != 1 || checkpoint.Turns[0].Status != Completed {
		t.Fatal(checkpoint)
	}
}

func TestInvalidToolArguments(t *testing.T) {
	for _, args := range []string{`{"path":"safe","path":"other"}`, `{} {}`, `{"nested":`} {
		if err := validateArguments([]byte(args)); err == nil {
			t.Fatal(args)
		}
	}
	if err := validateArguments([]byte(`{"nested":[{"value":1}]}`)); err != nil {
		t.Fatal(err)
	}
}
