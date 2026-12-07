package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/agent"
)

// Local compaction modes use the same Context -> Compactor -> PrepareUpdate ->
// commit -> Apply flow. Only the decision to wait before generation changes.
func ExampleAgent_Run_compaction() {
	for _, mode := range []agent.CompactionMode{agent.CompactionLocalSync, agent.CompactionLocalAsync} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		runner, err := agent.NewAgent(agent.Binding{
			Model: agent.Model{ID: "local", Context: 1_000, MaxOutputTokens: 100},
			Client: agent.ClientFunc(func(context.Context, agent.Request) (agent.Response, error) {
				return exampleAnswer(strings.Repeat("answer", 30)), nil
			}),
			Counter: exampleCounter(),
		}, agent.WithPrompt(agent.StaticPrompt("system")), agent.WithCompactionMode(mode),
			// Optional extension point. Without this option, the SDK uses the
			// selected model Client for an independent summarization request.
			agent.WithCompactor(agent.CompactorFunc(func(context.Context, agent.CompactionInput) (agent.CompactionResult, error) {
				return agent.CompactionResult{Summary: "short", ModelID: "summary", Usage: &agent.Usage{Input: 480, Output: 1}}, nil
			})),
		)
		if err != nil {
			cancel()
			fmt.Println(err)
			return
		}
		source := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
			var batch []agent.QueuedMessage
			for _, letter := range []string{"a", "b", "c"} {
				batch = append(batch, agent.QueuedMessage{ID: letter, Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: strings.Repeat(letter, 300)}}})
			}
			_, err := input.EnqueueBatch(ctx, batch)
			return err
		})
		if err := runner.Run(ctx, source, nil); err != nil {
			cancel()
			fmt.Println(err)
			return
		}
		snapshot, err := runner.Checkpoint(ctx)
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
		if mode == agent.CompactionLocalAsync {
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
	runner, err := agent.NewAgent(agent.Binding{
		Model: agent.Model{ID: "native", SupportsCompaction: true}, Client: client, Counter: exampleCounter(),
	}, agent.WithPrompt(agent.StaticPrompt("system")), agent.WithCompactionMode(agent.CompactionProvider))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := runner.Run(ctx, exampleSource("native", "保留目标，继续执行。"), nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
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

func (c *exampleNativeClient) Generate(_ context.Context, request agent.Request) (agent.Response, error) {
	c.calls++
	if c.calls == 1 {
		// This input figure is the adapter's confirmed post-compaction window
		// baseline. Compaction Usage is a separate record.
		tokens := int64(20)
		return agent.Response{FinishReason: agent.FinishCompaction, Compaction: &agent.NativeCompaction{
			Pause: true, CoveredGroups: request.GroupIDs,
			State: agent.ContinuationState{Adapter: "example", Version: "1", Payload: json.RawMessage(`{"checkpoint":"one"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens},
			Usage: &agent.Usage{Input: 200, Output: 20},
		}}, nil
	}
	c.incremental = request.Continuation != nil && len(request.Messages) == 0
	return exampleAnswer("continued"), nil
}

func ExampleContextCompactingClient() {
	ctx := context.Background()
	client := &exampleCompactEndpoint{}
	runner, err := agent.NewAgent(agent.Binding{
		Model:  agent.Model{ID: "endpoint", Context: 100, MaxOutputTokens: 10, SupportsCompaction: true},
		Client: client, Counter: exampleCounter(),
	}, agent.WithPrompt(agent.StaticPrompt("system")), agent.WithCompactionMode(agent.CompactionProvider))
	if err != nil {
		fmt.Println(err)
		return
	}
	// The complete input exceeds the local budget. This adapter offers an
	// explicit endpoint that can accept it and return a compacted checkpoint.
	if err := runner.Run(ctx, exampleSource("large", strings.Repeat("x", 200)), nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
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

func (c *exampleCompactEndpoint) CompactContext(_ context.Context, request agent.Request) (agent.NativeCompaction, error) {
	c.compacted = true
	tokens := int64(10)
	return agent.NativeCompaction{
		CoveredGroups: request.GroupIDs,
		State:         agent.ContinuationState{Adapter: "endpoint", Payload: json.RawMessage(`{"checkpoint":"compacted"}`), ConsumedGroups: request.GroupIDs, InputTokens: &tokens},
		Usage:         &agent.Usage{Input: 206, Output: 10},
	}, nil
}

func (*exampleCompactEndpoint) Generate(_ context.Context, request agent.Request) (agent.Response, error) {
	if request.Continuation == nil {
		return agent.Response{}, agent.ErrContextLimit
	}
	return exampleAnswer("continued after compaction"), nil
}

// Counter implementations count the final model-visible request, including
// system instructions and tool schemas. This byte counter is for the demo.
func exampleCounter() agent.Counter {
	return agent.CounterFunc(func(ctx context.Context, request agent.Request) (agent.Measurement, error) {
		if err := ctx.Err(); err != nil {
			return agent.Measurement{}, err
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
				return agent.Measurement{CounterID: "example-bytes"}, nil
			}
			tokens += *request.Continuation.InputTokens
		}
		return agent.Measurement{InputTokens: tokens, Known: true, Estimated: true, CounterID: "example-bytes"}, nil
	})
}

func ExampleAgent_Run_streaming() {
	runner, err := agent.NewAgent(agent.Binding{
		Model: agent.Model{ID: "stream", Stream: true}, Client: exampleStreamClient{},
	}, agent.WithPrompt(agent.StaticPrompt("Answer briefly.")), agent.WithStreaming(true))
	if err != nil {
		fmt.Println(err)
		return
	}
	err = runner.Run(context.Background(), exampleSource("stream", "hello"), agent.DispatchFunc(func(_ context.Context, notification agent.Notification) error {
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

func (exampleStreamClient) Generate(context.Context, agent.Request) (agent.Response, error) {
	return agent.Response{}, agent.ErrUnsupportedCapability
}
func (exampleStreamClient) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return &exampleStream{}, nil
}

type exampleStream struct{ index int }

func (s *exampleStream) Next(ctx context.Context) (agent.Delta, error) {
	if err := ctx.Err(); err != nil {
		return agent.Delta{}, err
	}
	s.index++
	switch s.index {
	case 1:
		return agent.Delta{Content: "Hello"}, nil
	case 2:
		return agent.Delta{Content: ", Keel"}, nil
	case 3:
		response := exampleAnswer("Hello, Keel")
		return agent.Delta{Response: &response}, nil
	default:
		return agent.Delta{}, io.EOF
	}
}
func (*exampleStream) Close() error { return nil }

func ExampleAgent_ReportToolResult() {
	var calls atomic.Int32
	catalog, err := agent.NewToolset(agent.Spec{
		Definition: agent.ToolDefinition{Name: "external_job", InputSchema: `{"type":"object"}`}, Version: "1",
		Run: func(context.Context, agent.CallContext, json.RawMessage) (agent.Output, error) {
			// A real executor submits its task with CallContext.ExecutionID.
			return agent.Output{Deferred: true}, nil
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	runner, err := agent.NewAgent(agent.Binding{
		Model: agent.Model{ID: "external", SupportsTools: true},
		Client: agent.ClientFunc(func(context.Context, agent.Request) (agent.Response, error) {
			if calls.Add(1) == 1 {
				return exampleToolCall("external_job", "job", `{}`), nil
			}
			return exampleAnswer("外部任务已完成。"), nil
		}),
	}, agent.WithPrompt(agent.StaticPrompt("Run the requested job.")), agent.WithToolProvider(catalog),
		agent.WithToolPolicy(agent.ToolPolicy{Available: []string{"external_job"}, AlwaysLoaded: []string{"external_job"}, Default: agent.Allow}))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = runner.Run(ctx, exampleSource("job", "执行任务"), agent.DispatchFunc(func(ctx context.Context, notification agent.Notification) error {
		if notification.Event == nil {
			return nil
		}
		if notification.Event.Kind == "ToolWaiting" {
			snapshot, err := runner.Checkpoint(ctx)
			if err != nil {
				return err
			}
			turn := snapshot.Turns[len(snapshot.Turns)-1]
			execution := turn.Executions[len(turn.Executions)-1]
			fmt.Println("等待状态:", snapshot.Status().Phase)
			return runner.ReportToolResult(ctx, agent.ToolReport{TurnID: turn.ID, CallID: execution.Call.ID, ExecutionID: execution.ID, Output: agent.Output{Text: "external result"}})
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
	runner, err := agent.NewAgent(agent.Binding{Model: agent.Model{ID: "interrupt"}, Client: agent.ClientFunc(func(ctx context.Context, _ agent.Request) (agent.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return agent.Response{}, ctx.Err()
		}
		return exampleAnswer("new answer"), nil
	})}, agent.WithPrompt(agent.StaticPrompt("Respond to the current task.")))
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	source := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		if _, err := input.Enqueue(ctx, agent.QueuedMessage{ID: "old", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "old task"}}}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := input.Enqueue(ctx, agent.QueuedMessage{ID: "new", Priority: agent.Immediate, Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "new task"}}})
		return err
	})
	if err := runner.Run(ctx, source, nil); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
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
