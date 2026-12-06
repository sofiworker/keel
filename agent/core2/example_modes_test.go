package core2_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/agent/core2"
)

// Local compaction modes use the same Context -> Compactor -> PrepareUpdate ->
// commit -> Apply flow. Only the decision to wait before generation changes.
func ExampleAgent_Run_compaction() {
	for _, mode := range []core2.CompactionMode{core2.CompactionLocalSync, core2.CompactionLocalAsync} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		agent, err := core2.NewAgent(core2.Binding{
			Model: core2.Model{ID: "local", Context: 1_000, MaxOutputTokens: 100},
			Client: core2.ClientFunc(func(context.Context, core2.Request) (core2.Response, error) {
				return exampleAnswer(strings.Repeat("answer", 30)), nil
			}),
			Counter: exampleCounter(),
		}, core2.WithPrompt(core2.StaticPrompt("system")), core2.WithCompactionMode(mode),
			// Optional extension point. Without this option, the SDK uses the
			// selected model Client for an independent summarization request.
			core2.WithCompactor(core2.CompactorFunc(func(context.Context, core2.CompactionInput) (core2.CompactionResult, error) {
				return core2.CompactionResult{Summary: "short", ModelID: "summary", Usage: &core2.Usage{Input: 480, Output: 1}}, nil
			})),
		)
		if err != nil {
			cancel()
			fmt.Println(err)
			return
		}
		source := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
			var batch []core2.QueuedMessage
			for _, letter := range []string{"a", "b", "c"} {
				batch = append(batch, core2.QueuedMessage{ID: letter, Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: strings.Repeat(letter, 300)}}})
			}
			_, err := input.EnqueueBatch(ctx, batch)
			return err
		})
		if err := agent.Run(ctx, source, nil); err != nil {
			cancel()
			fmt.Println(err)
			return
		}
		snapshot, err := agent.Checkpoint(ctx)
		cancel()
		if err != nil {
			fmt.Println(err)
			return
		}
		applied := false
		for _, record := range snapshot.Compactions {
			if record.Status == "applied" && record.After.InputTokens < record.Before.InputTokens {
				applied = true
			}
		}
		name := "sync"
		if mode == core2.CompactionLocalAsync {
			name = "async"
		}
		fmt.Println(name, "压缩已生效:", applied, "最后一轮:", snapshot.Turns[2].Status)
	}
	// Output:
	// sync 压缩已生效: true 最后一轮: completed
	// async 压缩已生效: true 最后一轮: completed
}

// Native compaction belongs to the provider adapter. The adapter maps the
// provider's result to confirmed coverage and a serializable continuation.
func ExampleAgent_Run_nativeCompaction() {
	ctx := context.Background()
	client := &exampleNativeClient{}
	agent, err := core2.NewAgent(core2.Binding{
		Model: core2.Model{ID: "native", SupportsCompaction: true}, Client: client, Counter: exampleCounter(),
	}, core2.WithPrompt(core2.StaticPrompt("system")), core2.WithCompactionMode(core2.CompactionProvider))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := agent.Run(ctx, exampleSource("native", "保留目标，继续执行。"), nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("原生状态已保存:", snapshot.Context.Continuation != nil)
	fmt.Println("下一请求只带增量:", client.incremental)
	fmt.Println("最后一轮:", snapshot.Turns[0].Status)
	// Output:
	// 原生状态已保存: true
	// 下一请求只带增量: true
	// 最后一轮: completed
}

type exampleNativeClient struct {
	calls       int
	incremental bool
}

func (c *exampleNativeClient) Generate(_ context.Context, request core2.Request) (core2.Response, error) {
	c.calls++
	if c.calls == 1 {
		// This input figure is the adapter's confirmed post-compaction window
		// baseline. Compaction Usage is a separate record.
		tokens := int64(20)
		return core2.Response{FinishReason: core2.FinishCompaction, Compaction: &core2.NativeCompaction{
			Pause: true, CoveredGroups: request.GroupIDs,
			State: core2.ContinuationState{Adapter: "example", Version: "1", Payload: json.RawMessage(`{"checkpoint":"one"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens},
			Usage: &core2.Usage{Input: 200, Output: 20},
		}}, nil
	}
	c.incremental = request.Continuation != nil && len(request.Messages) == 0
	return exampleAnswer("continued"), nil
}

func ExampleContextCompactingClient() {
	ctx := context.Background()
	client := &exampleCompactEndpoint{}
	agent, err := core2.NewAgent(core2.Binding{
		Model:  core2.Model{ID: "endpoint", Context: 100, MaxOutputTokens: 10, SupportsCompaction: true},
		Client: client, Counter: exampleCounter(),
	}, core2.WithPrompt(core2.StaticPrompt("system")), core2.WithCompactionMode(core2.CompactionProvider))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The complete input exceeds the local budget. This adapter offers an
	// explicit endpoint that can accept it and return a compacted checkpoint.
	if err := agent.Run(ctx, exampleSource("large", strings.Repeat("x", 200)), nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("调用显式压缩端点:", client.compacted)
	fmt.Println("完成状态:", snapshot.Turns[0].Status)
	// Output:
	// 调用显式压缩端点: true
	// 完成状态: completed
}

type exampleCompactEndpoint struct{ compacted bool }

func (c *exampleCompactEndpoint) CompactContext(_ context.Context, request core2.Request) (core2.NativeCompaction, error) {
	c.compacted = true
	tokens := int64(10)
	return core2.NativeCompaction{
		CoveredGroups: request.GroupIDs,
		State:         core2.ContinuationState{Adapter: "endpoint", Payload: json.RawMessage(`{"checkpoint":"compacted"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens},
		Usage:         &core2.Usage{Input: 206, Output: 10},
	}, nil
}

func (*exampleCompactEndpoint) Generate(_ context.Context, request core2.Request) (core2.Response, error) {
	if request.Continuation == nil {
		return core2.Response{}, core2.ErrContextLimit
	}
	return exampleAnswer("continued after compaction"), nil
}

// Counter implementations count the final model-visible request, including
// system instructions and tool schemas. This byte counter is for the demo.
func exampleCounter() core2.Counter {
	return core2.CounterFunc(func(ctx context.Context, request core2.Request) (core2.Measurement, error) {
		if err := ctx.Err(); err != nil {
			return core2.Measurement{}, err
		}
		tokens := int64(len(request.Prompt))
		for _, message := range request.Messages {
			tokens += int64(len(message.Content))
			for _, call := range message.Calls {
				tokens += int64(len(call.Name) + len(call.Arguments))
			}
		}
		for _, tool := range request.Tools {
			tokens += int64(len(tool.Name) + len(tool.Description) + len(tool.InputSchema))
		}
		if request.Continuation != nil {
			if request.Continuation.InputTokens == nil {
				return core2.Measurement{CounterID: "example-bytes"}, nil
			}
			tokens += *request.Continuation.InputTokens
		}
		return core2.Measurement{InputTokens: tokens, Known: true, Estimated: true, CounterID: "example-bytes"}, nil
	})
}

func ExampleAgent_Run_streaming() {
	agent, err := core2.NewAgent(core2.Binding{
		Model: core2.Model{ID: "stream", Stream: true}, Client: exampleStreamClient{},
	}, core2.WithPrompt(core2.StaticPrompt("Answer briefly.")), core2.WithStreaming(true))
	if err != nil {
		fmt.Println(err)
		return
	}
	err = agent.Run(context.Background(), exampleSource("stream", "hello"), core2.DispatchFunc(func(_ context.Context, notification core2.Notification) error {
		if notification.Delta != nil {
			fmt.Println("增量:", notification.Delta.Offset, notification.Delta.Content)
		}
		if notification.Event != nil && notification.Event.Message != nil && notification.Event.Kind == "TurnFinished" {
			fmt.Println("提交:", notification.Event.Message.Content)
		}
		return nil
	}))
	if err != nil {
		fmt.Println(err)
	}
	// Output:
	// 增量: 0 Hello
	// 增量: 5 , Keel
	// 提交: Hello, Keel
}

type exampleStreamClient struct{}

func (exampleStreamClient) Generate(context.Context, core2.Request) (core2.Response, error) {
	return core2.Response{}, core2.ErrUnsupportedCapability
}
func (exampleStreamClient) Stream(context.Context, core2.Request) (core2.Stream, error) {
	return &exampleStream{}, nil
}

type exampleStream struct{ index int }

func (s *exampleStream) Next(ctx context.Context) (core2.Delta, error) {
	if err := ctx.Err(); err != nil {
		return core2.Delta{}, err
	}
	s.index++
	switch s.index {
	case 1:
		return core2.Delta{Content: "Hello"}, nil
	case 2:
		return core2.Delta{Content: ", Keel"}, nil
	case 3:
		response := exampleAnswer("Hello, Keel")
		return core2.Delta{Response: &response}, nil
	default:
		return core2.Delta{}, io.EOF
	}
}
func (*exampleStream) Close() error { return nil }

func ExampleAgent_ReportToolResult() {
	var calls atomic.Int32
	catalog, err := core2.NewToolset(core2.Spec{
		Definition: core2.ToolDefinition{Name: "external_job", InputSchema: `{"type":"object"}`}, Version: "1",
		Run: func(context.Context, core2.CallContext, json.RawMessage) (core2.Output, error) {
			// A real executor submits its task with CallContext.ExecutionID.
			return core2.Output{Deferred: true}, nil
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	agent, err := core2.NewAgent(core2.Binding{
		Model: core2.Model{ID: "external", SupportsTools: true},
		Client: core2.ClientFunc(func(context.Context, core2.Request) (core2.Response, error) {
			if calls.Add(1) == 1 {
				return exampleToolCall("external_job", "job", `{}`), nil
			}
			return exampleAnswer("外部任务已完成。"), nil
		}),
	}, core2.WithPrompt(core2.StaticPrompt("Run the requested job.")), core2.WithToolProvider(catalog),
		core2.WithToolPolicy(core2.ToolPolicy{Available: []string{"external_job"}, AlwaysLoaded: []string{"external_job"}, Default: core2.Allow}))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = agent.Run(ctx, exampleSource("job", "执行任务"), core2.DispatchFunc(func(ctx context.Context, notification core2.Notification) error {
		if notification.Event == nil {
			return nil
		}
		if notification.Event.Kind == "ToolWaiting" {
			snapshot, err := agent.Checkpoint(ctx)
			if err != nil {
				return err
			}
			turn := snapshot.Turns[len(snapshot.Turns)-1]
			execution := turn.Executions[len(turn.Executions)-1]
			fmt.Println("等待状态:", snapshot.Status().Phase)
			return agent.ReportToolResult(ctx, core2.ToolReport{TurnID: turn.ID, CallID: execution.Call.ID, ExecutionID: execution.ID, Output: core2.Output{Text: "external result"}})
		}
		if notification.Event.Kind == "TurnFinished" && notification.Event.Message != nil {
			fmt.Println(notification.Event.Message.Content)
		}
		return nil
	}))
	if err != nil {
		fmt.Println(err)
	}
	// Output:
	// 等待状态: waiting_tool_result
	// 外部任务已完成。
}

func ExampleAgent_Run_immediate() {
	started := make(chan struct{})
	var calls atomic.Int32
	agent, err := core2.NewAgent(core2.Binding{Model: core2.Model{ID: "interrupt"}, Client: core2.ClientFunc(func(ctx context.Context, _ core2.Request) (core2.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return core2.Response{}, ctx.Err()
		}
		return exampleAnswer("new answer"), nil
	})}, core2.WithPrompt(core2.StaticPrompt("Respond to the current task.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		if _, err := input.Enqueue(ctx, core2.QueuedMessage{ID: "old", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "old task"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := input.Enqueue(ctx, core2.QueuedMessage{ID: "new", Priority: core2.Immediate, Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "new task"}}})
		return err
	})
	if err := agent.Run(ctx, source, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, turn := range snapshot.Turns {
		fmt.Println(turn.InputID, turn.Status)
	}
	// Output:
	// old interrupted
	// new completed
}
