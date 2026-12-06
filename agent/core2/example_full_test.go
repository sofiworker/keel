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

// ExampleAgent_Run_full demonstrates a full-featured Agent configuration that
// exercises all core2 SDK capabilities end-to-end:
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

	files := core2.NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := files.WriteFile(ctx, "/project/notes.txt", []byte(strings.Repeat("project notes line\n", 20)), 0o600); err != nil {
		fmt.Println(err)
		return
	}

	wsTool := core2.Spec{
		Definition: core2.ToolDefinition{
			Name:        "workspace_info",
			Description: "Return workspace directory from Sandbox.",
			InputSchema: `{"type":"object"}`,
		},
		Version: "1",
		Run: func(_ context.Context, call core2.CallContext, _ json.RawMessage) (core2.Output, error) {
			return core2.Output{Text: "dir=" + call.Workspace.WorkingDir}, nil
		},
	}
	box := &fullExampleSandbox{
		id:         "full-sandbox",
		capability: "cap-v2",
		generation: "gen-1",
		files:      files,
		executor:   exampleExecutor{files: files},
		tools:      []core2.Spec{wsTool},
	}

	readFile, writeFile := exampleFileTools()
	bashTool := core2.Spec{
		Definition: core2.ToolDefinition{
			Name:        "bash",
			Description: "Run a command in workspace.",
			InputSchema: `{"type":"object","properties":{"script":{"type":"string"}},"required":["script"]}`,
		},
		Version: "1",
		Run: func(ctx context.Context, call core2.CallContext, arguments json.RawMessage) (core2.Output, error) {
			var input struct{ Script string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return core2.Output{}, err
			}
			res, err := call.Sandbox.Executor().Exec(ctx, core2.ExecRequest{Script: input.Script, Dir: call.Workspace.WorkingDir})
			return core2.Output{Text: res.Stdout, IsError: res.ExitCode != 0}, err
		},
	}
	externalJob := core2.Spec{
		Definition: core2.ToolDefinition{
			Name:        "external_job",
			Description: "Trigger a deferred external job.",
			InputSchema: `{"type":"object"}`,
		},
		Version: "1",
		Run: func(context.Context, core2.CallContext, json.RawMessage) (core2.Output, error) {
			return core2.Output{Deferred: true}, nil
		},
	}
	catalog, err := core2.NewToolset(readFile, writeFile, bashTool, externalJob)
	if err != nil {
		fmt.Println(err)
		return
	}

	policy := core2.ToolPolicy{
		Revision:     "1",
		Available:    []string{core2.LoadTools, "workspace_info", "read_file", "write_file", "bash", "external_job"},
		AlwaysLoaded: []string{core2.LoadTools, "workspace_info"},
		Default:      core2.Allow,
		Rules: []core2.ToolRule{
			{
				Tool:     "write_file",
				Decision: core2.Deny,
				Match: func(args json.RawMessage) bool {
					var input struct{ Path string }
					return json.Unmarshal(args, &input) == nil && input.Path == "secret.txt"
				},
			},
			{Tool: "write_file", Decision: core2.Ask},
		},
	}

	ready := make(chan struct{})
	started := make(chan struct{})
	var modelCalls atomic.Int32
	var summaryCalls atomic.Int32
	var denyObserved atomic.Bool
	var artifactRead atomic.Bool

	primaryClient := &fullExampleClient{
		generateFn: func(_ context.Context, req core2.Request) (core2.Response, error) {
			// Built-in NewModelCompactor calls Generate with a summarization prompt.
			if strings.HasPrefix(req.Prompt, "Summarize the supplied conversation") {
				summaryCalls.Add(1)
				return exampleAnswer("compact summary"), nil
			}
			return core2.Response{}, core2.ErrUnsupportedCapability
		},
		streamFn: func(ctx context.Context, req core2.Request) ([]core2.Response, error) {
			switch modelCalls.Add(1) {
			case 1:
				close(started)
				select {
				case <-ready:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return []core2.Response{exampleToolCall(core2.LoadTools, "load-1", `{"names":["read_file","write_file","bash","external_job"]}`)}, nil
			case 2:
				return []core2.Response{{
					FinishReason: core2.FinishTools,
					Message: core2.Message{
						Role: core2.Assistant,
						Calls: []core2.ToolCall{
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
						return []core2.Response{exampleToolCall(core2.ReadArtifact, "page-1", string(args))}, nil
					}
				}
				return nil, core2.ErrNotFound
			case 4:
				for _, m := range req.Messages {
					if m.ReplyTo == "page-1" && strings.Contains(m.Content, "project notes") {
						artifactRead.Store(true)
					}
				}
				return []core2.Response{exampleToolCall("write_file", "deny-1", `{"path":"secret.txt","text":"blocked"}`)}, nil
			case 5:
				for _, m := range req.Messages {
					if m.ReplyTo == "deny-1" && m.IsError {
						denyObserved.Store(true)
					}
				}
				return []core2.Response{exampleToolCall("write_file", "write-1", `{"path":"result.txt","text":"reviewed"}`)}, nil
			case 6:
				return []core2.Response{exampleToolCall("external_job", "ext-1", `{}`)}, nil
			case 7:
				return []core2.Response{exampleAnswer("首轮全量流程完成。")}, nil
			default:
				return []core2.Response{exampleAnswer("续接与压缩后回答。")}, nil
			}
		},
	}

	secondaryClient := &fullExampleClient{
		streamFn: func(_ context.Context, req core2.Request) ([]core2.Response, error) {
			last := req.Messages[len(req.Messages)-1].Content
			return []core2.Response{exampleAnswer("次模型回复: " + last)}, nil
		},
	}

	primary := core2.Binding{
		Model:   core2.Model{ID: "primary", Revision: "1", Context: 2_000, MaxOutputTokens: 200, SupportsTools: true, Stream: true},
		Client:  primaryClient,
		Counter: exampleCounter(),
	}
	secondary := core2.Binding{
		Model:   core2.Model{ID: "secondary", Revision: "1", Context: 2_000, MaxOutputTokens: 200, SupportsTools: true, Stream: true},
		Client:  secondaryClient,
		Counter: exampleCounter(),
	}

	store := core2.NewMemoryStore()
	artifacts := core2.NewMemoryArtifactStore()
	limits := core2.DefaultLimits()
	limits.QueueCapacity = 32
	limits.MaxModelCalls = 12

	var inputLabelCalls, outputLabelCalls, summaryLabelCalls atomic.Int32
	agent, err := core2.NewAgent(
		primary,
		core2.WithModels(secondary),
		core2.WithPrompt(core2.PromptFunc(func(_ context.Context, input core2.PromptContext) (core2.SystemPrompt, error) {
			return core2.SystemPrompt{
				Content: fmt.Sprintf("dir=%s cap=%s model=%s", input.Workspace.Binding.WorkingDir, input.Workspace.CapabilityVersion, input.Model.ID),
				Version: "1",
			}, nil
		})),
		core2.WithSandbox(box),
		core2.WithWorkspaceProvider(core2.WorkspaceProviderFunc(func(_ context.Context, _ core2.WorkspaceContext) (core2.Workspace, error) {
			return core2.Workspace{
				ID:         "project",
				Revision:   "1",
				WorkingDir: "/project",
				Resources:  []core2.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}},
			}, nil
		})),
		core2.WithWorkspaceResolver(core2.DefaultWorkspaceResolver{}),
		core2.WithToolProvider(catalog),
		core2.WithToolPolicy(policy),
		core2.WithAuthorizer(core2.AuthorizerFunc(func(_ context.Context, input core2.ToolAuthorization) (core2.Decision, error) {
			if input.Call.Name == "write_file" {
				return core2.Ask, nil
			}
			return core2.Allow, nil
		})),
		core2.WithStore(store),
		core2.WithLimits(limits),
		core2.WithCompactionMode(core2.CompactionLocalSync),
		core2.WithOffload(artifacts, 128),
		core2.WithLabels(map[string]core2.LabelRenderer{
			core2.InputOffloaded: core2.LabelRendererFunc(func(label core2.Label) (string, error) {
				data, ok := label.Data.(core2.InputOffloadedData)
				if !ok {
					return "", core2.ErrInput
				}
				inputLabelCalls.Add(1)
				return fmt.Sprintf("[input:%s]", data.ReferenceID), nil
			}),
			core2.ToolOutputOffloaded: core2.LabelRendererFunc(func(label core2.Label) (string, error) {
				data, ok := label.Data.(core2.ToolOutputOffloadedData)
				if !ok {
					return "", core2.ErrInput
				}
				outputLabelCalls.Add(1)
				return fmt.Sprintf("[output:%s]", data.ReferenceID), nil
			}),
			core2.ContextSummary: core2.LabelRendererFunc(func(label core2.Label) (string, error) {
				data, ok := label.Data.(core2.ContextSummaryData)
				if !ok {
					return "", core2.ErrInput
				}
				summaryLabelCalls.Add(1)
				return "[summary:" + data.Content + "]", nil
			}),
		}),
		core2.WithStreaming(true),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	var acks atomic.Int32
	var deltas atomic.Int32
	dispatch := core2.DispatchFunc(func(ctx context.Context, n core2.Notification) error {
		if n.Delta != nil {
			deltas.Add(1)
		}
		if n.Event == nil {
			return nil
		}
		switch n.Event.Kind {
		case "ApprovalRequested":
			return agent.ResolveApproval(ctx, core2.ApprovalDecision{ID: n.Event.Detail, Decision: core2.Allow})
		case "ToolWaiting":
			snap, err := agent.Checkpoint(ctx)
			if err != nil {
				return err
			}
			turn := snap.Turns[len(snap.Turns)-1]
			exec := turn.Executions[len(turn.Executions)-1]
			return agent.ReportToolResult(ctx, core2.ToolReport{
				TurnID:      turn.ID,
				CallID:      exec.Call.ID,
				ExecutionID: exec.ID,
				Output:      core2.Output{Text: "job done"},
			})
		case "TurnFinished":
			if n.Event.Message != nil {
				fmt.Println("完成:", n.Event.Message.Content)
			}
		}
		return nil
	})

	source1 := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		longPrompt := "请审阅项目笔记：" + strings.Repeat("详细背景信息 ", 20)
		if _, err := input.Enqueue(ctx, core2.QueuedMessage{
			ID: "turn-1",
			Value: core2.InputMessage{
				Message: core2.Message{Role: core2.User, Content: longPrompt},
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
		if _, err := input.EnqueueBatch(ctx, []core2.QueuedMessage{
			{ID: "follow-up", Priority: core2.Next, Value: core2.InputMessage{ModelID: "secondary", Message: core2.Message{Role: core2.User, Content: "旧问题"}}},
			{ID: "withdraw", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "撤回"}}},
		}); err != nil {
			return err
		}
		if err := agent.ReplacePending(ctx, "follow-up", core2.Message{Role: core2.User, Content: "已改写的问题"}); err != nil {
			return err
		}
		if err := agent.CancelPending(ctx, "withdraw"); err != nil {
			return err
		}
		close(ready)
		return nil
	})

	if err := agent.Run(ctx, source1, dispatch); err != nil {
		fmt.Println(err)
		return
	}

	// Same Agent runs a second time to continue the session and trigger built-in NewModelCompactor.
	source2 := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		_, err := input.EnqueueBatch(ctx, []core2.QueuedMessage{
			{ID: "turn-3", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: strings.Repeat("a", 350)}}},
			{ID: "turn-4", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: strings.Repeat("b", 350)}}},
			{ID: "turn-5", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "最终确认"}}},
		})
		return err
	})
	if err := agent.Run(ctx, source2, dispatch); err != nil {
		fmt.Println(err)
		return
	}

	snap, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}

	var cursor uint64
	for {
		events, err := agent.Events(ctx, cursor, 32)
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
	restored, err := core2.NewAgent(
		primary,
		core2.WithModels(secondary),
		core2.WithPrompt(core2.StaticPrompt("restored")),
		core2.WithSandbox(box),
		core2.WithWorkspaceResolver(core2.DefaultWorkspaceResolver{}),
		core2.WithToolProvider(catalog),
		core2.WithToolPolicy(policy),
		core2.WithStore(store),
		core2.WithOffload(artifacts, 128),
		core2.WithCompactionMode(core2.CompactionLocalSync),
		core2.WithStreaming(true),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := restored.RunWithSession(ctx, agent.SessionID(), exampleSource("turn-6", "恢复后继续"), dispatch); err != nil {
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
	files      core2.FileSystem
	executor   core2.Executor
	tools      []core2.Spec
}

func (s *fullExampleSandbox) ID() string                                   { return s.id }
func (s *fullExampleSandbox) Files() core2.FileSystem                      { return s.files }
func (s *fullExampleSandbox) Executor() core2.Executor                     { return s.executor }
func (s *fullExampleSandbox) Capabilities(context.Context) (string, error) { return s.capability, nil }
func (s *fullExampleSandbox) Generation() string                           { return s.generation }
func (s *fullExampleSandbox) Tools(context.Context) (core2.ToolSnapshot, error) {
	return core2.ToolSnapshot{Revision: "ws-1", Tools: append([]core2.Spec(nil), s.tools...)}, nil
}

type fullExampleClient struct {
	generateFn func(context.Context, core2.Request) (core2.Response, error)
	streamFn   func(context.Context, core2.Request) ([]core2.Response, error)
}

func (c *fullExampleClient) Generate(ctx context.Context, req core2.Request) (core2.Response, error) {
	if c.generateFn != nil {
		return c.generateFn(ctx, req)
	}
	return core2.Response{}, core2.ErrUnsupportedCapability
}

func (c *fullExampleClient) Stream(ctx context.Context, req core2.Request) (core2.Stream, error) {
	responses, err := c.streamFn(ctx, req)
	if err != nil {
		return nil, err
	}
	var deltas []core2.Delta
	for i := range responses {
		resp := responses[i]
		if resp.Message.Content != "" {
			deltas = append(deltas, core2.Delta{Content: resp.Message.Content})
		}
		deltas = append(deltas, core2.Delta{Response: &resp})
	}
	return &fullExampleStream{deltas: deltas}, nil
}

type fullExampleStream struct {
	deltas []core2.Delta
	index  int
}

func (s *fullExampleStream) Next(ctx context.Context) (core2.Delta, error) {
	if err := ctx.Err(); err != nil {
		return core2.Delta{}, err
	}
	if s.index >= len(s.deltas) {
		return core2.Delta{}, io.EOF
	}
	d := s.deltas[s.index]
	s.index++
	return d, nil
}
func (*fullExampleStream) Close() error { return nil }
