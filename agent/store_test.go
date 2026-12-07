package agent

import (
	"context"
	"errors"
	"testing"
)

func TestStoreCommitAndCheckpoints(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	initial := Checkpoint{ID: "s"}
	if err := store.Create(ctx, initial); err != nil {
		t.Fatal(err)
	}
	next := initial
	next.Turns = []Turn{{ID: "t", InputID: "input", Status: Completed, Messages: []Message{{Role: User, Content: "original"}}}}
	commit := Commit{OperationID: "operation", Checkpoint: next, Events: []Event{{Kind: "TurnFinished"}}}
	revision, err := store.Commit(ctx, "s", commit)
	if err != nil || revision != 1 {
		t.Fatal(revision, err)
	}
	revision, err = store.Commit(ctx, "s", commit)
	if err != nil || revision != 1 {
		t.Fatal(revision, err)
	}
	commit.Checkpoint.Turns[0].Messages[0].Content = "changed"
	if _, err := store.Commit(ctx, "s", commit); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	checkpoint, err := store.Load(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	checkpoint.Turns[0].Messages[0].Content = "mutated"
	again, err := store.Load(ctx, "s")
	if err != nil || again.Turns[0].Messages[0].Content != "original" {
		t.Fatal(again, err)
	}
	events, err := store.Events(ctx, "s", 0, 10)
	if err != nil || len(events) != 1 || events[0].Seq != 1 {
		t.Fatal(events, err)
	}
}

type failingCommitStore struct{ Store }

func (f failingCommitStore) Commit(context.Context, string, Commit) (uint64, error) {
	return 0, ErrConflict
}
func TestCheckpointStopsExternalCall(t *testing.T) {
	called := false
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { called = true; return final("bad"), nil }), WithStore(failingCommitStore{NewMemoryStore()}))
	session, err := agent.initializeSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	err = session.Run(context.Background(), sourceMessages("hi"), nil)
	if !errors.Is(err, ErrCheckpoint) || called {
		t.Fatal(err, called)
	}
}

func TestStoreRejectsChangedExecutionAndMultipleActiveTurns(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	initial := Checkpoint{ID: "active", ActiveTurnID: "t", Turns: []Turn{{ID: "t", InputID: "input", Status: WaitingApproval, Executions: []ToolExecution{{ID: "e", Call: ToolCall{ID: "c", Name: "write", Arguments: `{}`}, ToolVersion: "1", Status: "waiting_approval"}}}}}
	if err := store.Create(ctx, initial); err != nil {
		t.Fatal(err)
	}
	next := clone(initial)
	next.Turns[0].Executions[0].Call.Arguments = `{"different":true}`
	if _, err := store.Commit(ctx, "active", Commit{OperationID: "change", Checkpoint: next}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	next = clone(initial)
	next.Turns = append(next.Turns, Turn{ID: "another", Status: Preparing})
	if _, err := store.Commit(ctx, "active", Commit{OperationID: "multiple", Checkpoint: next}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}
