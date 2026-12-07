package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/agent"
)

// Run owns Source, inputQueue, Turn and Context. This example exercises dynamic
// tool loading, automatic offload, approval, pending input controls and recovery.
func ExampleAgent_Run() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Workspace paths belong to the selected Sandbox.
	files := agent.NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := files.WriteFile(ctx, "/project/notes.txt", []byte(strings.Repeat("project notes\n", 100)), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	box, err := agent.NewSandbox("example-sandbox", files, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	workspace := agent.Workspace{
		ID: "project", Revision: "1", WorkingDir: "/project",
		Resources: []agent.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}},
	}
	readFile, writeFile := exampleFileTools()
	catalog, err := agent.NewToolset(readFile, writeFile)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The provider is consulted before every request, including tool follow-ups.
	provider := agent.ToolProviderFunc(func(ctx context.Context, input agent.ToolResolveContext) (agent.ToolSnapshot, error) {
		return catalog.Resolve(ctx, input)
	})
	policy := agent.ToolPolicy{
		Revision: "1", Available: []string{agent.LoadTools, "read_file", "write_file"},
		AlwaysLoaded: []string{agent.LoadTools}, Default: agent.Allow,
		Rules: []agent.ToolRule{{Tool: "write_file", Decision: agent.Ask}},
	}
	// Fake model responses keep the example offline and deterministic.
	ready := make(chan struct{})
	started := make(chan struct{})
	var modelCalls atomic.Int32
	var artifactRead atomic.Bool
	client := agent.ClientFunc(func(ctx context.Context, request agent.Request) (agent.Response, error) {
		switch modelCalls.Add(1) {
		case 1:
			close(started)
			select {
			case <-ready:
			case <-ctx.Done():
				return agent.Response{}, ctx.Err()
			}
			return exampleToolCall(agent.LoadTools, "load", `{"names":["read_file","write_file"]}`), nil
		case 2:
			return exampleToolCall("read_file", "read", `{"path":"notes.txt"}`), nil
		case 3:
			// The SDK has offloaded the long tool result. Read a page through
			// the SDK-provided tool using its structured reference.
			for _, message := range request.Messages {
				if message.ReplyTo == "read" && len(message.References) > 0 {
					arguments, err := json.Marshal(map[string]any{"id": message.References[0].ID, "offset": 0, "limit": 64})
					if err != nil {
						return agent.Response{}, err
					}
					return exampleToolCall(agent.ReadArtifact, "page", string(arguments)), nil
				}
			}
			return agent.Response{}, agent.ErrNotFound
		case 4:
			for _, message := range request.Messages {
				if message.ReplyTo == "page" && strings.Contains(message.Content, "project notes") {
					artifactRead.Store(true)
				}
			}
			return exampleToolCall("write_file", "write", `{"path":"result.txt","text":"reviewed"}`), nil
		default:
			return exampleAnswer("文件已审阅并保存。"), nil
		}
	})
	primary := agent.Binding{
		Model:  agent.Model{ID: "primary", Revision: "1", Context: 64_000, MaxOutputTokens: 2_000, SupportsTools: true},
		Client: client, Counter: agent.Token{},
	}
	secondary := agent.Binding{
		Model: agent.Model{ID: "secondary", Revision: "1", SupportsTools: true},
		Client: agent.ClientFunc(func(context.Context, agent.Request) (agent.Response, error) {
			return exampleAnswer("补充问题已回答。"), nil
		}),
	}
	store := agent.NewMemoryStore()
	artifacts := agent.NewMemoryArtifactStore()
	limits := agent.DefaultLimits()
	limits.QueueCapacity = 32
	var labelCalls atomic.Int32
	runner, err := agent.NewAgent(primary,
		agent.WithModels(secondary),
		agent.WithPrompt(agent.PromptFunc(func(_ context.Context, input agent.PromptContext) (agent.SystemPrompt, error) {
			return agent.SystemPrompt{Content: "你是项目助手，主要工作目录为 " + input.Workspace.Binding.WorkingDir, Version: "1"}, nil
		})),
		agent.WithSandbox(box), agent.WithWorkspace(workspace),
		agent.WithToolProvider(provider), agent.WithToolPolicy(policy),
		agent.WithAuthorizer(agent.AuthorizerFunc(func(_ context.Context, input agent.ToolAuthorization) (agent.Decision, error) {
			if input.Call.Name == "write_file" {
				return agent.Ask, nil
			}
			return agent.Allow, nil
		})),
		agent.WithStore(store), agent.WithLimits(limits),
		agent.WithCompactionMode(agent.CompactionLocalAsync),
		agent.WithOffload(artifacts, 256),
		agent.WithLabels(map[string]agent.LabelRenderer{
			agent.ToolOutputOffloaded: agent.LabelRendererFunc(func(label agent.Label) (string, error) {
				data, ok := label.Data.(agent.ToolOutputOffloadedData)
				if !ok {
					return "", agent.ErrInput
				}
				labelCalls.Add(1)
				return fmt.Sprintf("工具正文已保存为 %s。使用 %s 按 offset、limit 分页读取。", data.ReferenceID, data.ReadTool), nil
			}),
		}),
	)
	if err != nil {
		fmt.Println(err)
		return
	}

	var acknowledgements atomic.Int32
	source := agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		_, err := input.Enqueue(ctx, agent.QueuedMessage{
			ID: "review", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "审阅 notes.txt 并保存结论。"},
				Ack: func(context.Context) error { acknowledgements.Add(1); return nil }},
		})
		if err != nil {
			return err
		}
		select {
		case <-started:
		case <-ctx.Done():
			return ctx.Err()
		}
		// ready keeps the first request open while pending inputs are edited.
		_, err = input.EnqueueBatch(ctx, []agent.QueuedMessage{
			{ID: "follow-up", Priority: agent.Next, Value: agent.InputMessage{ModelID: "secondary", Message: agent.Message{Role: agent.User, Content: "原问题"}}},
			{ID: "withdraw", Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: "待撤回"}}},
		})
		if err != nil {
			return err
		}
		if err := runner.ReplacePending(ctx, "follow-up", agent.Message{Role: agent.User, Content: "补充说明项目结论。"}); err != nil {
			return err
		}
		if err := runner.CancelPending(ctx, "withdraw"); err != nil {
			return err
		}
		close(ready)
		return nil
	})
	dispatch := agent.DispatchFunc(func(ctx context.Context, notification agent.Notification) error {
		if notification.Event == nil {
			return nil
		}
		event := notification.Event
		switch event.Kind {
		case "ApprovalRequested":
			fmt.Println("写入等待审批。")
			// A real UI submits this decision from its approval handler.
			return runner.ResolveApproval(ctx, agent.ApprovalDecision{ID: event.Detail, Decision: agent.Allow})
		case "TurnFinished":
			if event.Message != nil {
				fmt.Println(event.Message.Content)
			}
		}
		return nil
	})
	if err := runner.Run(ctx, source, dispatch); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	data, err := files.ReadFile(ctx, "/project/result.txt")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("轮数:", len(snapshot.Turns), "状态:", snapshot.Status().Phase)
	fmt.Println("已读取 offload:", artifactRead.Load(), "自定义 label:", labelCalls.Load() > 0)
	fmt.Println("接收确认:", acknowledgements.Load(), "文件:", string(data))

	// Committed events can be replayed after reconnecting an SSE subscription.
	var cursor uint64
	for {
		events, err := runner.Events(ctx, cursor, 16)
		if err != nil {
			fmt.Println(err)
			return
		}
		if len(events) == 0 {
			break
		}
		cursor = events[len(events)-1].Seq
	}
	fmt.Println("事件已追读:", cursor == snapshot.EventSeq)
	if err := catalog.Replace(readFile); err != nil {
		fmt.Println(err)
		return
	}
	policy.Revision = "2"
	policy.Available, policy.AlwaysLoaded = []string{"read_file"}, []string{"read_file"}
	if err := runner.UpdateToolPolicy(policy); err != nil {
		fmt.Println(err)
		return
	}

	// Another Agent restores the same session with its Store and artifact data.
	// Durable integrations supply persistent implementations of both stores.
	restored, err := agent.NewAgent(primary,
		agent.WithPrompt(agent.StaticPrompt("继续处理已有会话。")),
		agent.WithModels(secondary), agent.WithStore(store),
		agent.WithSandbox(box), agent.WithWorkspace(workspace),
		agent.WithToolProvider(catalog), agent.WithToolPolicy(policy),
		agent.WithOffload(artifacts, 256),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := restored.RunWithSession(ctx, runner.SessionID(), exampleSource("resume", "继续。"), nil); err != nil {
		fmt.Println(err)
		return
	}
	resumed, err := restored.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("恢复后轮数:", len(resumed.Turns))
	// Output:
	// 写入等待审批。
	// 文件已审阅并保存。
	// 补充问题已回答。
	// 轮数: 2 状态: idle
	// 已读取 offload: true 自定义 label: true
	// 接收确认: 1 文件: reviewed
	// 事件已追读: true
	// 恢复后轮数: 3
}

func exampleAnswer(content string) agent.Response {
	return agent.Response{Message: agent.Message{Role: agent.Assistant, Content: content}, FinishReason: agent.FinishStop}
}

func exampleToolCall(name, id, arguments string) agent.Response {
	return agent.Response{Message: agent.Message{Role: agent.Assistant, Calls: []agent.ToolCall{{ID: id, Name: name, Arguments: arguments}}}, FinishReason: agent.FinishTools}
}

func exampleSource(id, content string) agent.Source {
	return agent.SourceFunc(func(ctx context.Context, input agent.InputWriter) error {
		_, err := input.Enqueue(ctx, agent.QueuedMessage{ID: id, Value: agent.InputMessage{Message: agent.Message{Role: agent.User, Content: content}}})
		return err
	})
}

func exampleFileTools() (agent.Spec, agent.Spec) {
	read := agent.Spec{
		Definition: agent.ToolDefinition{Name: "read_file", Description: "Read a workspace file.", InputSchema: `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`}, Version: "1",
		Run: func(ctx context.Context, call agent.CallContext, arguments json.RawMessage) (agent.Output, error) {
			var input struct{ Path string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return agent.Output{}, err
			}
			data, err := call.Sandbox.Files().ReadFile(ctx, call.Workspace.ResolvePath(input.Path))
			return agent.Output{Text: string(data)}, err
		},
	}
	write := agent.Spec{
		Definition: agent.ToolDefinition{Name: "write_file", Description: "Write a workspace file after approval.", InputSchema: `{"type":"object","properties":{"path":{"type":"string"},"text":{"type":"string"}},"required":["path","text"]}`}, Version: "1",
		Run: func(ctx context.Context, call agent.CallContext, arguments json.RawMessage) (agent.Output, error) {
			var input struct{ Path, Text string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return agent.Output{}, err
			}
			err := call.Sandbox.Files().WriteFile(ctx, call.Workspace.ResolvePath(input.Path), []byte(input.Text), 0o600)
			return agent.Output{Text: "written"}, err
		},
	}
	validate := func(arguments json.RawMessage) error {
		var input struct{ Path string }
		if err := json.Unmarshal(arguments, &input); err != nil {
			return err
		}
		if input.Path == "" {
			return agent.ErrInput
		}
		return nil
	}
	read.Validate, write.Validate = validate, validate
	return read, write
}
