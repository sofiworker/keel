package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestAgentConfiguration(t *testing.T) {
	client := ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil })
	binding := testBinding(client)
	if _, err := New(binding); !errors.Is(err, ErrConfig) {
		t.Fatal(err)
	}
	for name, option := range map[string]Option{"nil": nil, "nil store": WithStore(nil), "mode": WithCompactionMode(99), "nil sandbox": WithSandbox(nil), "limits": WithLimits(Limits{}), "label": WithLabels(map[string]LabelRenderer{"": nil}), "offload": WithOffload(nil, 0), "resolver": WithWorkspaceResolver(nil), "policy": WithToolPolicy(ToolPolicy{Default: 99})} {
		t.Run(name, func(t *testing.T) {
			if _, err := New(binding, WithPrompt(StaticPrompt("")), option); err == nil {
				t.Fatal("accepted invalid option")
			}
		})
	}
	agent := newTestAgent(t, client, WithModels(Binding{Model: Model{ID: "other", Revision: "1"}, Client: client}, Binding{Model: Model{ID: "other", Revision: "2"}, Client: client}))
	for _, version := range []string{"1", "2"} {
		if _, err := agent.model("other", version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := agent.model("other", "3"); !errors.Is(err, ErrModelBindingUnavailable) {
		t.Fatal(err)
	}
	session, err := agent.initializeSession(context.Background(), WithSessionModel("other"))
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(context.Background())
	if checkpoint.ModelRevision != "2" {
		t.Fatal(checkpoint)
	}
}
func TestWorkspaceProviderAndOverride(t *testing.T) {
	ctx := context.Background()
	files := NewMemoryFileSystem()
	for _, dir := range []string{"/one", "/two"} {
		if err := files.MkdirAll(ctx, dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	box, err := NewSandbox("box", files, nil)
	if err != nil {
		t.Fatal(err)
	}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }), WithSandbox(box), WithWorkspace(Workspace{ID: "one", WorkingDir: "/one"}), WithWorkspaceProvider(WorkspaceProviderFunc(func(context.Context, WorkspaceContext) (Workspace, error) {
		return Workspace{ID: "two", WorkingDir: "/two"}, nil
	})))
	session, err := agent.initializeSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, _ := session.Checkpoint(ctx)
	if checkpoint.WorkspaceBinding.WorkingDir != "/two" {
		t.Fatal(checkpoint)
	}
	session, err = agent.initializeSession(ctx, WithSessionWorkspace(Workspace{ID: "override", WorkingDir: "/one"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Run(ctx, sourceMessages("hi"), nil); err != nil {
		t.Fatal(err)
	}
	checkpoint, _ = session.Checkpoint(ctx)
	if checkpoint.WorkspaceBinding.WorkingDir != "/one" {
		t.Fatal(checkpoint)
	}
}

func TestToolPolicyRules(t *testing.T) {
	policy := ToolPolicy{Available: []string{"write"}, Default: Ask, Rules: []ToolRule{{Tool: "write", Decision: Allow}, {Tool: "write", Decision: Deny, Match: func(args json.RawMessage) bool { return string(args) == `{"protected":true}` }}}}
	if policy.authorize(ToolCall{Name: "write", Arguments: `{}`}) != Allow || policy.authorize(ToolCall{Name: "write", Arguments: `{"protected":true}`}) != Deny || policy.permits("exec") {
		t.Fatal(policy)
	}
	agent := newTestAgent(t, ClientFunc(func(context.Context, Request) (Response, error) { return final("ok"), nil }))
	first := agent.toolPolicy().Revision
	if err := agent.UpdateToolPolicy(policy); err != nil {
		t.Fatal(err)
	}
	if agent.toolPolicy().Revision == first {
		t.Fatal("policy generation unchanged")
	}
	policy.Available[0] = "changed"
	if !agent.toolPolicy().permits("write") {
		t.Fatal("policy aliases caller")
	}
}

func TestArtifactStoreAndToken(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryArtifactStore()
	key, err := store.Put(ctx, []byte("abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.Read(ctx, key, 2, 2)
	if err != nil || string(data) != "cd" {
		t.Fatal(data, err)
	}
	if _, err := store.Read(ctx, key, -1, 1); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
	if _, err := store.Read(ctx, "missing", 0, 1); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	measurement, err := (Token{}).Count(ctx, Request{Prompt: "test"})
	if err != nil || !measurement.Known || !measurement.Estimated || measurement.InputTokens == 0 {
		t.Fatal(measurement, err)
	}
	measurement, err = (Token{}).Count(ctx, Request{Continuation: &ContinuationState{}})
	if err != nil || measurement.Known {
		t.Fatal(measurement, err)
	}
}
