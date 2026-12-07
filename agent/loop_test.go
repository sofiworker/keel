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

func testBinding(client Client) Binding {
	return Binding{Model: Model{ID: "main", Revision: "1", SupportsTools: true}, Client: client, Counter: textCounter()}
}
func final(text string) Response {
	return Response{Message: Message{Role: Assistant, Content: text}, FinishReason: FinishStop}
}
func call(name, key, args string) Response {
	return Response{Message: Message{Role: Assistant, Calls: []ToolCall{{ID: key, Name: name, Arguments: args}}}, FinishReason: FinishTools}
}
func sourceMessages(messages ...string) Source {
	return SourceFunc(func(ctx context.Context, input InputWriter) error {
		for _, text := range messages {
			if _, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: text}}}); err != nil {
				return err
			}
		}
		return nil
	})
}
func newTestAgent(t *testing.T, client Client, options ...Option) *Agent {
	t.Helper()
	options = append([]Option{WithPrompt(StaticPrompt("system"))}, options...)
	agent, err := NewAgent(testBinding(client), options...)
	if err != nil {
		t.Fatal(err)
	}
	return agent
}
func runSession(t *testing.T, agent *Agent, source Source, dispatch Dispatch) Checkpoint {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := agent.Run(ctx, source, dispatch); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := agent.Checkpoint(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return checkpoint
}
func TestToolLoopAndPromptSnapshot(t *testing.T) {
	var promptCalls atomic.Int32
	var modelCalls atomic.Int32
	set, err := NewToolset(Spec{Definition: ToolDefinition{Name: "echo", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(_ context.Context, _ CallContext, _ json.RawMessage) (Output, error) {
		return Output{Text: "tool result"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := ClientFunc(func(_ context.Context, request Request) (Response, error) {
		index := modelCalls.Add(1)
		if request.ModelID != "main" || request.Prompt != "dynamic" {
			t.Errorf("request: %+v", request)
		}
		if index == 1 {
			return call("echo", "call", `{}`), nil
		}
		if len(request.Messages) < 3 || request.Messages[len(request.Messages)-1].ReplyTo != "call" {
			t.Errorf("history: %+v", request.Messages)
		}
		return final("answer"), nil
	})
	agent := newTestAgent(t, client, WithPrompt(PromptFunc(func(context.Context, PromptContext) (SystemPrompt, error) {
		promptCalls.Add(1)
		return SystemPrompt{Content: "dynamic"}, nil
	})), WithToolProvider(set), WithToolPolicy(ToolPolicy{Available: []string{"echo"}, AlwaysLoaded: []string{"echo"}, Default: Allow}))
	snapshot := runSession(t, agent, sourceMessages("question"), nil)
	if len(snapshot.Turns) != 1 || snapshot.Turns[0].Status != Completed || promptCalls.Load() != 1 || modelCalls.Load() != 2 || snapshot.Status().Phase != Idle {
		t.Fatal(snapshot, promptCalls.Load(), modelCalls.Load())
	}
}
func TestApprovalSynchronizesSessionAndTurn(t *testing.T) {
	var calls atomic.Int32
	var executions atomic.Int32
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
	session, _ := agent.initializeSession(context.Background())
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
	go func() { done <- session.Run(ctx, sourceMessages("write"), dispatch) }()
	select {
	case event := <-approvals:
		checkpoint, _ := session.Checkpoint(ctx)
		if checkpoint.Status().Phase != SessionWaitingApproval || checkpoint.Turns[0].Status != WaitingApproval || executions.Load() != 0 {
			t.Fatal(checkpoint)
		}
		if err := session.ResolveApproval(ctx, ApprovalDecision{ID: event.Detail, Decision: Allow}); err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(ctx)
	if checkpoint.Turns[0].Status != Completed || executions.Load() != 1 {
		t.Fatal(checkpoint)
	}
}
func TestDynamicLoadTools(t *testing.T) {
	var calls atomic.Int32
	set, _ := NewToolset(Spec{Definition: ToolDefinition{Name: "query", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) { return Output{Text: "rows"}, nil }})
	agent := newTestAgent(t, ClientFunc(func(_ context.Context, request Request) (Response, error) {
		found := false
		for _, definition := range request.Tools {
			if definition.Name == "query" {
				found = true
			}
		}
		switch calls.Add(1) {
		case 1:
			if found {
				t.Error("query loaded too early")
			}
			return call(LoadTools, "load", `{"names":["query"]}`), nil
		case 2:
			if !found {
				t.Error("query missing")
			}
			return call("query", "query-1", `{}`), nil
		default:
			return final("done"), nil
		}
	}), WithToolProvider(set), WithToolPolicy(ToolPolicy{Available: []string{LoadTools, "query"}, AlwaysLoaded: []string{LoadTools}, Default: Allow}))
	snapshot := runSession(t, agent, sourceMessages("query data"), nil)
	if snapshot.Turns[0].Status != Completed || len(snapshot.Loaded) != 1 {
		t.Fatal(snapshot)
	}
}
func TestImmediateDiscardsLateResponse(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	agent := newTestAgent(t, ClientFunc(func(_ context.Context, request Request) (Response, error) {
		for _, msg := range request.Messages {
			if msg.Role == User && msg.Content == "new" {
				return final("new answer"), nil
			}
		}
		once.Do(func() { close(started) })
		<-release
		return final("late"), nil
	}))
	source := SourceFunc(func(ctx context.Context, input InputWriter) error {
		if _, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: Message{Role: User, Content: "old"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		if _, err := input.Enqueue(ctx, QueuedMessage{Priority: Immediate, Value: InputMessage{Message: Message{Role: User, Content: "new"}}}); err != nil {
			return err
		}
		close(release)
		return nil
	})
	snapshot := runSession(t, agent, source, nil)
	if len(snapshot.Turns) != 2 || snapshot.Turns[0].Status != Interrupted || snapshot.Turns[1].Status != Completed {
		t.Fatal(snapshot)
	}
	for _, turn := range snapshot.Turns {
		for _, msg := range turn.Messages {
			if msg.Content == "late" {
				t.Fatal("late response committed")
			}
		}
	}
}

type readFailStore struct {
	Store
	reads atomic.Int32
}

func (s *readFailStore) Load(context.Context, string) (Checkpoint, error) {
	s.reads.Add(1)
	return Checkpoint{}, ErrNotFound
}
func TestChatDoesNotLoadHistory(t *testing.T) {
	store := &readFailStore{Store: NewMemoryStore()}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }), WithStore(store))
	snapshot, err := agent.Chat(context.Background(), Message{Role: User, Content: "hi"})
	if err != nil || snapshot.Turns[0].Status != Completed || store.reads.Load() != 0 {
		t.Fatal(snapshot, err)
	}
	if _, err := agent.loadSession(context.Background(), "missing"); !errors.Is(err, ErrNotFound) || store.reads.Load() != 1 {
		t.Fatal(err)
	}
}
func TestOffloadUsesCustomLabel(t *testing.T) {
	agent := newTestAgent(t, ClientFunc(func(_ context.Context, request Request) (Response, error) {
		if !strings.Contains(request.Messages[0].Content, "custom-reference") || strings.Contains(request.Messages[0].Content, strings.Repeat("x", 100)) {
			t.Errorf("offload: %+v", request)
		}
		return final("ok"), nil
	}), WithOffload(NewMemoryArtifactStore(), 10), WithLabels(map[string]LabelRenderer{InputOffloaded: LabelRendererFunc(func(label Label) (string, error) {
		data, ok := label.Data.(OffloadedData)
		if !ok || data.ReferenceID == "" {
			t.Error(label)
		}
		return "custom-reference", nil
	})}))
	snapshot := runSession(t, agent, sourceMessages(strings.Repeat("x", 200)), nil)
	if snapshot.Turns[0].Status != Completed || len(snapshot.Context.Entries[0].Messages[0].References) != 1 {
		t.Fatal(snapshot)
	}
}
