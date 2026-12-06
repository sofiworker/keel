package core2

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

func TestAsyncRefreshKeepsOutputCommittedDuringCompaction(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var calls atomic.Int32
	set, err := NewToolset(Spec{Definition: ToolDefinition{Name: "echo", InputSchema: `{"type":"object"}`}, Version: "1", Run: func(context.Context, CallContext, json.RawMessage) (Output, error) {
		return Output{Text: strings.Repeat("result", 30)}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	binding := testBinding(ClientFunc(func(ctx context.Context, request Request) (Response, error) {
		if calls.Add(1) == 1 {
			select {
			case <-started:
			case <-ctx.Done():
				return Response{}, ctx.Err()
			}
			return call("echo", "echo-call", `{}`), nil
		}
		if request.Messages[len(request.Messages)-1].ReplyTo != "echo-call" {
			t.Error("tool output lost after refresh")
		}
		return final("done"), nil
	}))
	binding.Model.Context = 1000
	binding.Model.MaxOutputTokens = 100
	store := NewMemoryStore()
	agent, err := New(binding, WithPrompt(StaticPrompt("system")), WithStore(store), WithToolProvider(set), WithToolPolicy(ToolPolicy{Available: []string{"echo"}, AlwaysLoaded: []string{"echo"}, Default: Allow}), WithCompactionMode(CompactionLocalAsync), WithCompactor(CompactorFunc(func(ctx context.Context, _ CompactionInput) (CompactionResult, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			return CompactionResult{Summary: "short", Usage: &Usage{Input: 480, Output: 1}}, nil
		case <-ctx.Done():
			return CompactionResult{}, ctx.Err()
		}
	})))
	if err != nil {
		t.Fatal(err)
	}
	initial := Checkpoint{ID: "async", ModelID: "main", ModelRevision: "1", CompactionMode: CompactionLocalAsync}
	for _, key := range []string{"a", "b", "c"} {
		initial.Context.Entries = append(initial.Context.Entries, ContextEntry{ID: key, TurnID: "old", Messages: []Message{{Role: User, Content: strings.Repeat(key, 240)}}})
	}
	if err := store.Create(context.Background(), initial); err != nil {
		t.Fatal(err)
	}
	session, err := agent.loadSession(context.Background(), initial.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := session.Run(ctx, sourceMessages(strings.Repeat("q", 100)), DispatchFunc(func(_ context.Context, n Notification) error {
		if n.Event != nil && n.Event.Kind == "ToolBatchCompleted" {
			close(release)
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(ctx)
	if checkpoint.Turns[0].Status != Completed || calls.Load() != 2 {
		t.Fatal(checkpoint)
	}
	found := false
	for _, entry := range checkpoint.Context.Entries {
		if entry.Summary == "short" {
			found = true
		}
	}
	if !found {
		t.Fatal("applied summary lost")
	}
}

func TestLocalCompactionModes(t *testing.T) {
	for _, mode := range []CompactionMode{CompactionLocalSync, CompactionLocalAsync} {
		t.Run(map[CompactionMode]string{CompactionLocalSync: "sync", CompactionLocalAsync: "async"}[mode], func(t *testing.T) {
			var compactCalls atomic.Int32
			compactor := CompactorFunc(func(context.Context, CompactionInput) (CompactionResult, error) {
				compactCalls.Add(1)
				return CompactionResult{Summary: "s", Usage: &Usage{Input: 100, Output: 1}}, nil
			})
			binding := testBinding(ClientFunc(func(_ context.Context, request Request) (Response, error) {
				return final(strings.Repeat("answer", 30)), nil
			}))
			binding.Model.Context = 1000
			binding.Model.MaxOutputTokens = 100
			agent, err := New(binding, WithPrompt(StaticPrompt("system")), WithCompactionMode(mode), WithCompactor(compactor))
			if err != nil {
				t.Fatal(err)
			}
			snapshot := runSession(t, agent, sourceMessages(strings.Repeat("a", 300), strings.Repeat("b", 300), strings.Repeat("c", 300)), nil)
			if compactCalls.Load() == 0 {
				t.Fatal("no compaction")
			}
			applied := false
			for _, record := range snapshot.Compactions {
				if record.Status == "applied" {
					applied = true
				}
			}
			if !applied || len(snapshot.Turns) != 3 || snapshot.Turns[2].Status != Completed {
				t.Fatalf("mode %v state %+v", mode, snapshot)
			}
		})
	}
}

type nativeClient struct{ calls atomic.Int32 }

func (c *nativeClient) Generate(_ context.Context, request Request) (Response, error) {
	if c.calls.Add(1) == 1 {
		tokens := int64(20)
		return Response{FinishReason: FinishCompaction, Compaction: &NativeCompaction{Pause: true, State: ContinuationState{Adapter: "native", Payload: json.RawMessage(`{"checkpoint":"one"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens}, CoveredGroups: request.GroupIDs}}, nil
	}
	if request.Continuation == nil || len(request.Messages) != 0 {
		return Response{}, ErrModelResponse
	}
	return final("continued"), nil
}
func TestProviderCompactionRefreshesBeforeContinuation(t *testing.T) {
	client := &nativeClient{}
	binding := testBinding(client)
	binding.Model.SupportsCompaction = true
	agent, err := New(binding, WithPrompt(StaticPrompt("system")), WithCompactionMode(CompactionProvider))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := runSession(t, agent, sourceMessages("hello"), nil)
	if snapshot.Turns[0].Status != Completed || client.calls.Load() != 2 || len(snapshot.Compactions) != 1 || snapshot.Context.Continuation == nil {
		t.Fatal(snapshot)
	}
}

type compactEndpointClient struct{}

func (compactEndpointClient) Generate(_ context.Context, request Request) (Response, error) {
	if request.Continuation == nil {
		return Response{}, ErrContextLimit
	}
	return final("ok"), nil
}
func (compactEndpointClient) CompactContext(_ context.Context, request Request) (NativeCompaction, error) {
	tokens := int64(1)
	return NativeCompaction{State: ContinuationState{Adapter: "endpoint", Payload: json.RawMessage(`{"id":"compact"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens}, CoveredGroups: request.GroupIDs}, nil
}
func TestExplicitNativeCompaction(t *testing.T) {
	binding := testBinding(compactEndpointClient{})
	binding.Model.Context = 100
	binding.Model.MaxOutputTokens = 10
	binding.Model.SupportsCompaction = true
	agent, err := New(binding, WithPrompt(StaticPrompt("s")), WithCompactionMode(CompactionProvider))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := runSession(t, agent, sourceMessages(strings.Repeat("x", 200)), nil)
	if snapshot.Turns[0].Status != Completed {
		t.Fatal(snapshot)
	}
}

func TestCompactionFailureDoesNotSendOverflow(t *testing.T) {
	var calls atomic.Int32
	binding := testBinding(ClientFunc(func(context.Context, Request) (Response, error) { calls.Add(1); return final("ok"), nil }))
	binding.Model.Context = 100
	binding.Model.MaxOutputTokens = 10
	agent, err := New(binding, WithPrompt(StaticPrompt("s")), WithCompactionMode(CompactionLocalSync))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := runSession(t, agent, sourceMessages(strings.Repeat("x", 200)), nil)
	if calls.Load() != 0 || snapshot.Turns[0].Status != Failed || !strings.Contains(snapshot.Turns[0].Failure, ErrContextLimit.Error()) {
		t.Fatal(snapshot)
	}
}

func TestCompactionStaleSourceRejected(t *testing.T) {
	c := NewContext(nil)
	view := ContextState{Generation: 2, Entries: []ContextEntry{{ID: "a", Messages: []Message{{Content: "changed"}}}}}
	candidate := CompactionCandidate{Plan: CompactionPlan{Generation: 2, Covered: []ContextEntry{{ID: "a", Messages: []Message{{Content: "original"}}}}}, Result: CompactionResult{Summary: "s"}}
	if _, err := c.PrepareUpdate(context.Background(), view, candidate, contextBinding(), nil); !errors.Is(err, ErrCompactionStale) {
		t.Fatal(err)
	}
}
