package core2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func textCounter() Counter {
	return CounterFunc(func(_ context.Context, request Request) (Measurement, error) {
		count := int64(len(request.Prompt))
		for _, message := range request.Messages {
			count += int64(len(message.Content))
			for _, call := range message.Calls {
				count += int64(len(call.Arguments))
			}
		}
		for _, tool := range request.Tools {
			count += int64(len(tool.InputSchema))
		}
		if request.Continuation != nil {
			if request.Continuation.InputTokens == nil {
				return Measurement{}, nil
			}
			count += *request.Continuation.InputTokens
		}
		return Measurement{InputTokens: count, Known: true, CounterID: "test"}, nil
	})
}
func contextBinding() Binding {
	return Binding{Model: Model{ID: "test", Context: 2000, MaxOutputTokens: 100}, Counter: textCounter()}
}
func TestContextRefreshPreservesLatestTail(t *testing.T) {
	ctx := context.Background()
	c := NewContext(CompactorFunc(func(context.Context, CompactionInput) (CompactionResult, error) {
		return CompactionResult{Summary: "short"}, nil
	}))
	c.state.Prompt = SystemPrompt{Content: "system"}
	c.state.Version = 1
	for _, key := range []string{"a", "b", "c", "d"} {
		c.state.Entries = append(c.state.Entries, ContextEntry{ID: key, TurnID: "old", Messages: []Message{{Role: User, Content: strings.Repeat(key, 300)}}})
	}
	plan, ok := c.PlanCompaction("active")
	if !ok {
		t.Fatal("no plan")
	}
	candidate, err := c.Compact(ctx, plan)
	if err != nil {
		t.Fatal(err)
	}
	c.state.Entries = append(c.state.Entries, ContextEntry{ID: "late", TurnID: "active", Messages: []Message{{Role: User, Content: "latest"}}})
	c.state.Version++
	update, err := c.PrepareUpdate(ctx, c.Snapshot(), candidate, contextBinding(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.state.Entries) != 5 {
		t.Fatal("candidate changed live state")
	}
	if err := c.Apply(update); err != nil {
		t.Fatal(err)
	}
	prepared, err := c.BuildRequest(ctx, contextBinding(), nil, CompactionDisabled)
	if err != nil {
		t.Fatal(err)
	}
	if got := prepared.Request.Messages[len(prepared.Request.Messages)-1].Content; got != "latest" {
		t.Fatal(got)
	}
	if len(c.state.Entries) != 4 || !strings.Contains(prepared.Request.Messages[0].Content, "short") {
		t.Fatal(c.state)
	}
	if err := c.Apply(update); !errors.Is(err, ErrCompactionStale) {
		t.Fatal(err)
	}
	changed := clone(candidate)
	changed.Plan.Covered[0].Messages[0].Content = "changed"
	if _, err := c.PrepareUpdate(ctx, c.Snapshot(), changed, contextBinding(), nil); !errors.Is(err, ErrCompactionStale) {
		t.Fatal(err)
	}
}
func TestNativeRefreshAndUnknownBudget(t *testing.T) {
	ctx := context.Background()
	c := NewContext(nil)
	c.state.Entries = []ContextEntry{{ID: "a", Messages: []Message{{Role: User, Content: "old"}}}, {ID: "b", Messages: []Message{{Role: User, Content: "new"}}}}
	before, err := c.BuildRequest(ctx, contextBinding(), nil, CompactionProvider)
	if err != nil {
		t.Fatal(err)
	}
	native := NativeCompaction{State: ContinuationState{Adapter: "test", Payload: json.RawMessage(`{"id":"state"}`), ConsumedGroups: []string{"a"}}, CoveredGroups: []string{"a"}}
	update, err := c.PrepareNativeUpdate(ctx, c.Snapshot(), before.Request, native, contextBinding(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(update); err != nil {
		t.Fatal(err)
	}
	prepared, err := c.BuildRequest(ctx, contextBinding(), nil, CompactionProvider)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Input.Known || len(prepared.Request.Messages) != 1 || prepared.Request.Messages[0].Content != "new" {
		t.Fatal(prepared)
	}
	native.CoveredGroups = []string{"not-sent"}
	if _, err := c.PrepareNativeUpdate(ctx, c.Snapshot(), before.Request, native, contextBinding(), nil); !errors.Is(err, ErrModelResponse) {
		t.Fatal(err)
	}
}
func TestModelCompactorAndLabels(t *testing.T) {
	binding := contextBinding()
	binding.Client = ClientFunc(func(_ context.Context, request Request) (Response, error) {
		if len(request.Tools) > 0 {
			t.Error("summary has tools")
		}
		return Response{Message: Message{Role: Assistant, Content: "summary"}, FinishReason: FinishStop}, nil
	})
	compactor, err := NewModelCompactor(binding)
	if err != nil {
		t.Fatal(err)
	}
	result, err := compactor.Compact(context.Background(), CompactionInput{PreviousSummary: "old", Messages: []Message{{Role: User, Content: "hello"}}})
	if err != nil || result.Summary != "summary" {
		t.Fatal(result, err)
	}
	rendered, err := (labels{}).Render(Label{Name: ContextSummary, Data: ContextSummaryData{Content: "</context_summary>"}})
	if err != nil || strings.Contains(rendered, "</context_summary></") {
		t.Fatal(rendered, err)
	}
}

func TestLabelExtensibility(t *testing.T) {
	ctx := context.Background()

	t.Run("TypedAndSelfRenderingAndDefaultFallback", func(t *testing.T) {
		type memoryData struct{ Key string }
		type customSelf struct{ Note string }

		reg := labels{
			"memory": TypedLabelRenderer(func(d memoryData) (string, error) {
				return "[mem:" + d.Key + "]", nil
			}),
			"": LabelRendererFunc(func(l Label) (string, error) {
				return "[fallback:" + l.Name + "]", nil
			}),
		}

		out, err := reg.Render(Label{Name: "memory", Data: memoryData{Key: "user_pref"}})
		if err != nil || out != "[mem:user_pref]" {
			t.Fatalf("unexpected typed render: %q err=%v", out, err)
		}

		out, err = reg.Render(Label{Name: "self", Data: LabelRendererFunc(func(Label) (string, error) {
			return "[self-rendered]", nil
		})})
		if err != nil || out != "[self-rendered]" {
			t.Fatalf("unexpected self render: %q err=%v", out, err)
		}

		out, err = reg.Render(Label{Name: "unknown", Data: customSelf{Note: "x"}})
		if err != nil || out != "[fallback:unknown]" {
			t.Fatalf("unexpected fallback render: %q err=%v", out, err)
		}
	})

	t.Run("MessageAndEntryLabelsInAgentRun", func(t *testing.T) {
		var seen Request
		agent := newTestAgent(t, ClientFunc(func(_ context.Context, req Request) (Response, error) {
			seen = req
			return final("ok"), nil
		}), WithDefaultLabelRenderer(LabelRendererFunc(func(l Label) (string, error) {
			return fmt.Sprintf("[%s:%v]", l.Name, l.Data), nil
		})))

		err := agent.Run(ctx, MessagesSource(Message{
			Role:    User,
			Content: "hello",
			Labels:  []Label{{Name: "custom.hint", Data: "use-cache"}},
		}), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(seen.Messages) != 1 || !strings.Contains(seen.Messages[0].Content, "[custom.hint:use-cache]") {
			t.Fatalf("expected custom label in request content, got %+v", seen.Messages)
		}
	})
}
