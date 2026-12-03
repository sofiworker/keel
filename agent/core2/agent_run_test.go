package core2

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAgentRunOwnsSessionAndContext(t *testing.T) {
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	if agent.SessionID() != "" {
		t.Fatal("unexpected initial session")
	}
	if _, err := agent.Snapshot(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := agent.Run(context.Background(), sourceMessages("first"), nil); err != nil {
		t.Fatal(err)
	}
	id := agent.SessionID()
	if id == "" || agent.session == nil || agent.context == nil {
		t.Fatal("agent has no execution state")
	}
	// Run retains ownership until all cooperative workers have exited.
	deadline := time.After(time.Second)
	for {
		err := agent.Run(context.Background(), sourceMessages("second"), nil)
		if !errors.Is(err, ErrSessionBusy) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("agent did not release execution")
		default:
		}
	}
	snapshot, _ := agent.Snapshot(context.Background())
	if agent.SessionID() != id || len(snapshot.Turns) != 2 || len(agent.context.state.Entries) != 4 {
		t.Fatal(snapshot)
	}
	restored := newTestAgent(t, agent.binding.Client, WithStore(agent.store))
	if err := restored.RunWithSession(context.Background(), id, sourceMessages("third"), nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = restored.Snapshot(context.Background())
	if len(snapshot.Turns) != 3 || restored.SessionID() != id {
		t.Fatal(snapshot)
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
