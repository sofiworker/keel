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

// ExampleAgent_Run_full demonstrates a full-featured Agent configuration that
// exercises all agent SDK capabilities end-to-end:
//   - Multi-model binding (primary + secondary) with streaming responses
//   - Dynamic Prompt reading WorkspaceSnapshot.CapabilityVersion
//   - Sandbox implementing Sandbox, SandboxCapabilities, SandboxGeneration, and WorkspaceToolSource
//   - WorkspaceProvider + DefaultWorkspaceResolver + Executor
//   - Dynamic Toolset + load_tools + Spec.Validate + ToolRule (Deny with Match & Ask) + Authorizer
//   - ApprovalRequested -> ResolveApproval, Deferred tool -> ReportToolResult
//   - WithOffload + read_artifact + custom LabelRenderer for InputOffloaded, ToolOutputOffloaded, ContextSummary
//   - Built-in NewModelCompactor (no WithCompactor override) with CompactionLocalSync
//   - Source Ack, Next priority, ReplacePending, CancelPending
//   - Same-Agent multi-Run continuation, Events cursor replay, and RunWithSession recovery
func ExampleAgent_Run_full() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	files := agent.NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := files.WriteFile(ctx, "/project/notes.txt", []byte(strings.Repeat("project notes line\n", 20)), 0o600); err != nil {
		fmt.Println(err)
		return
	}

	wsTool := agent.Spec{
		Definition: agent.ToolDefinition{
			Name:        "workspace_info",
			Description: "Return workspace directory from Sandbox.",
			InputSchema: `{"type":"object"}`,
		},
		Version: "1",
		Run: func(_ context.Context, call agent.CallContext, _ json.RawMessage) (agent.Output, error) {
			return agent.Output{Text: "dir=" + call.Workspace.WorkingDir}, nil
		},
	}
	box := &fullExampleSandbox{
		id:         "full-sandbox",
		capability: "cap-v2",
		generation: "gen-1",
		files:      files,
		executor:   exampleExecutor{files: files},
		tools:      []agent.Spec{wsTool},
	}

	readFile, writeFile := exampleFileTools()
	bashTool := agent.Spec{
		Definition: agent.ToolDefinition{
			Name:        "bash",
			Description: "Run a command in workspace.",
			InputSchema: `{"type":"object","properties":{"script":{"type":"string"}},"required":["script"]}`,
		},
		Version: "1",
		Run: func(ctx context.Context, call agent.CallContext, arguments json.RawMessage) (agent.Output, error) {
			var input struct{ Script string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return agent.Output{}, err
			}
			res, err := call.Sandbox.Executor().Exec(ctx, agent.ExecRequest{Script: input.Script, Dir: call.Workspace.WorkingDir})
			return agent.Output{Text: res.Stdout, IsError: res.ExitCode != 0}, err
		},
	}
	externalJob := agent.Spec{
		Definition: agent.ToolDefinition{
			Name:        "external_job",
			Description: "Trigger a deferred external job.",
			InputSchema: `{"type":"object"}`,
		},
		Version: "1",
		Run: func(context.Context, agent.CallContext, json.RawMessage) (agent.Output, error) {
			return agent.Output{Deferred: true}, nil
		},
	}
	catalog, err := agent.NewToolset(readFile, writeFile, bashTool, externalJob)
	if err != nil {
		fmt.Println(err)
		return
	}

	policy := agent.ToolPolicy{
		Revision:     "1",
		Available:    []string{agent.LoadTools, "workspace_info", "read_file", "write_file", "bash", "external_job"},
		AlwaysLoaded: []string{agent.LoadTools, "workspace_info"},
		Default:      agent.Allow,
		Rules: []agent.ToolRule{
			{
				Tool:     "write_file",
				Decision: agent.Deny,
				Match: func(args json.RawMessage) bool {
					var input struct{ Path string }
					return json.Unmarshal(args, &input) == nil && input.Path == "secret.txt"
				},
			},
			{Tool: "write_file", Decision: agent.Ask},
		},
	}

	ready := make(chan struct{})
	started := make(chan struct{})
	var modelCalls atomic.Int32
	var summaryCalls atomic.Int32
	var denyObserved atomic.Bool
	var artifactRead atomic.Bool

	primaryClient := &fullExampleClient{
		generateFn: func(_ context.Context, req agent.Request) (agent.Response, error) {
			// Built-in NewModelCompactor calls Generate with a summarization prompt.
			if strings.HasPrefix(req.Prompt, "Summarize the supplied conversation") {
				summaryCalls.Add(1)
				return exampleAnswer("compact summary"), nil
			}
			return agent.Response{}, agent.ErrUnsupportedCapability
		},
		streamFn: func(ctx context.Context, req agent.Request) ([]agent.Response, error) {
			switch modelCalls.Add(1) {
			case 1:
				close(started)
				select {
				case <-ready:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return []agent.Response{exampleToolCall(agent.LoadTools, "load-1", `{"names":["read_file","write_file","bash","external_job"]}`)}, nil
			case 2:
				return []agent.Response{{
					FinishReason: agent.FinishTools,
					Message: agent.Message{
						Role: agent.Assistant,
						Calls: []agent.ToolCall{
							{ID: "ws-1", Name: "workspace_info", Arguments: `{}`},
							{ID: "read-1", Name: "read_file", Arguments: `{"path":"notes.txt"}`},
							{ID: "bash-1", Name: "bash", Arguments: `{"script":"cat notes.txt"}`},
						},
					},
				}}, nil
			case 3:
				for _, m := range req.Messages {
					if m.ReplyTo == "read-1" && len(m.References) > 0 {
						args, _ := json.Marshal(map[string]any{"id": m.References[0].ID, "offset": 0, "limit": 32})
						return []agent.Response{exampleToolCall(agent.ReadArtifact, "page-1", string(args))}, nil
					}
				}
				return nil, agent.ErrNotFound
			case 4:
				for _, m := range req.Messages {
					if m.ReplyTo == "page-1" && strings.Contains(m.Content, "project notes") {
						artifactRead.Store(true)
					}
				}
				return []agent.Response{exampleToolCall("write_file", "deny-1", `{"path":"secret.txt","text":"blocked"}`)}, nil
			case 5:
				for _, m := range req.Messages {
					if m.ReplyTo == "deny-1" && m.IsError {
						denyObserved.Store(true)
					}
				}
				return []agent.Response{exampleToolCall("write_file", "write-1", `{"path":"result.txt","text":"reviewed"}`)}, nil
			case 6:
				return []agent.Response{exampleToolCall("external_job", "ext-1", `{}`)}, nil
			case 7:
				return []agent.Response{exampleAnswer("首轮全量流程完成。")}, nil
			default:
				return []agent.Response{exampleAnswer("续接与压缩后回答。")}, nil
			}
		},
	}

	secondaryClient := &fullExampleClient{
		streamFn: func(_ context.Context, req agent.Request) ([]agent.Response, error) {
			last := req.Messages[len(req.Messages)-1].Content
			return []agent.Response{exampleAnswer("次模型回复: " + last)}, nil
		},
	}

	primary := agent.Binding{
		Model:   agent.Model{ID: "primary", Revision: "1", Context: 2_000, MaxOutputTokens: 200, SupportsTools: true, Stream: true},
		Client:  primaryClient,
		Counter: exampleCounter(),
	}
	secondary := agent.Binding{
		Model:   agent.Model{ID: "secondary", Revision: "1", Context: 2_000, MaxOutputTokens: 200, SupportsTools: true, Stream: true},
		Client:  secondaryClient,
		Counter: exampleCounter(),
	}

	store := agent.NewMemoryStore()
	artifacts := agent.NewMemoryArtifactStore()
	limits := agent.DefaultLimits()
	limits.QueueCapacity = 32
	limits.MaxModelCalls = 12

	var inputLabelCalls, outputLabelCalls, summaryLabelCalls atomic.Int32
	runner, err := agent.NewAgent(
		primary,
		agent.WithModels(secondary),
		agent.WithPrompt(agent.PromptFunc(func(_ context.Context, input agent.PromptContext) (agent.SystemPrompt, error) {
			return agent.SystemPrompt{
				Content: fmt.Sprintf("dir=%s cap=%s model=%s", input.Workspace.Binding.WorkingDir, input.Workspace.CapabilityVersion, input.Model.ID),
				Version: "1",
			}, nil
		})),
		agent.WithSandbox(box),
		agent.WithWorkspaceProvider(agent.WorkspaceProviderFunc(func(_ context.Context, _ agent.WorkspaceContext) (agent.Workspace, error) {
			return agent.Workspace{
				ID:         "project",
				Revision:   "1",
				WorkingDir: "/project",
				Resources:  []agent.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}},
			}, nil
		})),
		agent.WithWorkspaceResolver(agent.DefaultWorkspaceResolver{}),
		agent.WithToolProvider(catalog),
		agent.WithToolPolicy(policy),
		agent.WithAuthorizer(agent.AuthorizerFunc(func(_ context.Context, input agent.ToolAuthorization) (agent.Decision, error) {
			if input.Call.Name == "write_file" {
				return agent.Ask, nil
			}
			return agent.Allow, nil
		})),
		agent.WithStore(store),
		agent.WithLimits(limits),
		agent.WithCompactionMode(agent.CompactionLocalSync),
		agent.WithOffload(artifacts, 128),
		agent.WithLabels(map[string]agent.LabelRenderer{
			agent.InputOffloaded: agent.LabelRendererFunc(func(label agent.Label) (string, error) {
				data, ok := label.Data.(agent.InputOffloadedData)
				if !ok {
					return "", agent.ErrInput
				}
				inputLabelCalls.Add(1)
				return fmt.Sprintf("[input:%s]", data.ReferenceID), nil
			}),
			agent.ToolOutputOffloaded: agent.LabelRendererFunc(func(label agent.Label) (string, error) {
				data, ok := label.Data.(agent.ToolOutputOffloadedData)
				if !ok {
					return "", agent.ErrInput
				}
				outputLabelCalls.Add(1)
				return fmt.Sprintf("[output:%s]", data.ReferenceID), nil
			}),
			agent.ContextSummary: agent.LabelRendererFunc(func(label agent.Label) (string, error) {
				data, ok := label.Data.(agent.ContextSummaryData)
				if !ok {
					return "", agent.ErrInput
				}
				summaryLabelCalls.Add(1)
				return "[summary:" + data.Content + "]", nil
			}),
		}),
		agent.WithStreaming(true),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	var acks atomic.Int32
	var deltas atomic.Int32
	dispatch := agent.DispatchFunc(func(ctx context.Context, n agent.Notification) error {
		if n.Delta != nil {
			deltas.Add(1)
		}
		if n.Event == nil {
			return nil
		}
		switch n.Event.Kind {
		case "ApprovalRequested":
			return runner.ResolveApproval(ctx, agent.ApprovalDecision{ID: n.Event.Detail, Decision: agent.Allow})
		case "ToolWaiting":
			snap, err := runner.Checkpoint(ctx)
			if err != nil {
				return err
			}
			turn := snap.Turns[len(snap.Turns)-1]
			exec := turn.Executions[len(turn.Executions)-1]
			return runner.ReportToolResult(ctx, agent.ToolReport{
				TurnID:      turn.ID,
				CallID:      exec.Call.ID,
				ExecutionID: exec.ID,
				Output:      agent.Output{Text: "job done"},
			})
		case "TurnFinished":
			if n.Event.Message != nil {
				fmt.Println("完成:", n.Event.Message.Content)
			}
		}
		return nil
	})

	source1 := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		longPrompt := "请审阅项目笔记：" + strings.Repeat("详细背景信息 ", 20)
		if _, err := input.Enqueue(ctx, agent.QueuedMessage{
			ID: "turn-1",
			Value: agent.InputMessage{
				Message: agent.Message{Role: agent.User, Content: longPrompt},
				Ack:     func(context.Context) error { acks.Add(1); return nil },
			},
		}); err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		if _, err := input.EnqueueBatch(ctx, []agent.QueuedMessage{
			{ID: "follow-up", Priority: agent.Next, Value: agent.InputMessage{ModelID: "secondary", Message: agent.Message{Role: agent.User, Content: "旧问题"}}},
			{ID: "withdraw", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "撤回"}}},
		}); err != nil {
			return err
		}
		if err := runner.ReplacePending(ctx, "follow-up", agent.Message{Role: agent.User, Content: "已改写的问题"}); err != nil {
			return err
		}
		if err := runner.CancelPending(ctx, "withdraw"); err != nil {
			return err
		}
		close(ready)
		return nil
	})

	if err := runner.Run(ctx, source1, dispatch); err != nil {
		fmt.Println(err)
		return
	}

	// Same Agent runs a second time to continue the session and trigger built-in NewModelCompactor.
	source2 := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		_, err := input.EnqueueBatch(ctx, []agent.QueuedMessage{
			{ID: "turn-3", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: strings.Repeat("a", 350)}}},
			{ID: "turn-4", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: strings.Repeat("b", 350)}}},
			{ID: "turn-5", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "最终确认"}}},
		})
		return err
	})
	if err := runner.Run(ctx, source2, dispatch); err != nil {
		fmt.Println(err)
		return
	}

	snap, err := runner.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}

	var cursor uint64
	for {
		events, err := runner.Events(ctx, cursor, 32)
		if err != nil {
			fmt.Println(err)
			return
		}
		if len(events) == 0 {
			break
		}
		cursor = events[len(events)-1].Seq
	}

	// Restore session on a new Agent; SandboxGeneration is validated on load.
	restored, err := agent.NewAgent(
		primary,
		agent.WithModels(secondary),
		agent.WithPrompt(agent.StaticPrompt("restored")),
		agent.WithSandbox(box),
		agent.WithWorkspaceResolver(agent.DefaultWorkspaceResolver{}),
		agent.WithToolProvider(catalog),
		agent.WithToolPolicy(policy),
		agent.WithStore(store),
		agent.WithOffload(artifacts, 128),
		agent.WithCompactionMode(agent.CompactionLocalSync),
		agent.WithStreaming(true),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := restored.RunWithSession(ctx, runner.SessionID(), exampleSource("turn-6", "恢复后继续"), dispatch); err != nil {
		fmt.Println(err)
		return
	}
	resumed, err := restored.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}

	fmt.Println("规则拒绝生效:", denyObserved.Load(), "读取artifact:", artifactRead.Load())
	fmt.Println("自定义label(输入/输出/摘要):", inputLabelCalls.Load() > 0, outputLabelCalls.Load() > 0, summaryLabelCalls.Load() > 0)
	fmt.Println("内置压缩调用:", summaryCalls.Load() > 0, "压缩记录数:", len(snap.Compactions) > 0)
	fmt.Println("流式增量:", deltas.Load() > 0, "Ack:", acks.Load(), "事件追读:", cursor == snap.EventSeq)
	fmt.Println("能力版本:", snap.WorkspaceBinding.SandboxGeneration, "恢复后轮数:", len(resumed.Turns))
	// Output:
	// 完成: 首轮全量流程完成。
	// 完成: 次模型回复: 已改写的问题
	// 完成: 续接与压缩后回答。
	// 完成: 续接与压缩后回答。
	// 完成: 续接与压缩后回答。
	// 规则拒绝生效: true 读取artifact: true
	// 自定义label(输入/输出/摘要): true true true
	// 内置压缩调用: true 压缩记录数: true
	// 流式增量: true Ack: 1 事件追读: true
	// 能力版本: gen-1 恢复后轮数: 6
}

type fullExampleSandbox struct {
	id         string
	capability string
	generation string
	files      agent.FileSystem
	executor   agent.Executor
	tools      []agent.Spec
}

func (s *fullExampleSandbox) ID() string                                   { return s.id }
func (s *fullExampleSandbox) Files() agent.FileSystem                      { return s.files }
func (s *fullExampleSandbox) Executor() agent.Executor                     { return s.executor }
func (s *fullExampleSandbox) Capabilities(context.Context) (string, error) { return s.capability, nil }
func (s *fullExampleSandbox) Generation() string                           { return s.generation }
func (s *fullExampleSandbox) Tools(context.Context) (agent.ToolSnapshot, error) {
	return agent.ToolSnapshot{Revision: "ws-1", Tools: append([]agent.Spec(nil), s.tools...)}, nil
}

type fullExampleClient struct {
	generateFn func(context.Context, agent.Request) (agent.Response, error)
	streamFn   func(context.Context, agent.Request) ([]agent.Response, error)
}

func (c *fullExampleClient) Generate(ctx context.Context, req agent.Request) (agent.Response, error) {
	if c.generateFn != nil {
		return c.generateFn(ctx, req)
	}
	return agent.Response{}, agent.ErrUnsupportedCapability
}

func (c *fullExampleClient) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	responses, err := c.streamFn(ctx, req)
	if err != nil {
		return nil, err
	}
	var deltas []agent.Delta
	for i := range responses {
		resp := responses[i]
		if resp.Message.Content != "" {
			deltas = append(deltas, agent.Delta{Content: resp.Message.Content})
		}
		deltas = append(deltas, agent.Delta{Response: &resp})
	}
	return &fullExampleStream{deltas: deltas}, nil
}

type fullExampleStream struct {
	deltas []agent.Delta
	index  int
}

func (s *fullExampleStream) Next(ctx context.Context) (agent.Delta, error) {
	if err := ctx.Err(); err != nil {
		return agent.Delta{}, err
	}
	if s.index >= len(s.deltas) {
		return agent.Delta{}, io.EOF
	}
	d := s.deltas[s.index]
	s.index++
	return d, nil
}
func (*fullExampleStream) Close() error { return nil }
