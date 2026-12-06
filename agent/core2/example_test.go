package core2_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/agent/core2"
)

// Run owns Source, inputQueue, Turn and Context. This example exercises dynamic
// tool loading, automatic offload, approval, pending input controls and recovery.
func ExampleAgent_Run() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Workspace paths belong to the selected Sandbox.
	files := core2.NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := files.WriteFile(ctx, "/project/notes.txt", []byte(strings.Repeat("project notes\n", 100)), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	box, err := core2.NewSandbox("example-sandbox", files, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	workspace := core2.Workspace{
		ID: "project", Revision: "1", WorkingDir: "/project",
		Resources: []core2.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}},
	}
	readFile, writeFile := exampleFileTools()
	catalog, err := core2.NewToolset(readFile, writeFile)
	if err != nil {
		fmt.Println(err)
		return
	}
	// The provider is consulted before every request, including tool follow-ups.
	provider := core2.ToolProviderFunc(func(ctx context.Context, input core2.ToolResolveContext) (core2.ToolSnapshot, error) {
		return catalog.Resolve(ctx, input)
	})
	policy := core2.ToolPolicy{
		Revision: "1", Available: []string{core2.LoadTools, "read_file", "write_file"},
		AlwaysLoaded: []string{core2.LoadTools}, Default: core2.Allow,
		Rules: []core2.ToolRule{{Tool: "write_file", Decision: core2.Ask}},
	}
	// Fake model responses keep the example offline and deterministic.
	ready := make(chan struct{})
	started := make(chan struct{})
	var modelCalls atomic.Int32
	var artifactRead atomic.Bool
	client := core2.ClientFunc(func(ctx context.Context, request core2.Request) (core2.Response, error) {
		switch modelCalls.Add(1) {
		case 1:
			close(started)
			select {
			case <-ready:
			case <-ctx.Done():
				return core2.Response{}, ctx.Err()
			}
			return exampleToolCall(core2.LoadTools, "load", `{"names":["read_file","write_file"]}`), nil
		case 2:
			return exampleToolCall("read_file", "read", `{"path":"notes.txt"}`), nil
		case 3:
			// The SDK has offloaded the long tool result. Read a page through
			// the SDK-provided tool using its structured reference.
			for _, message := range request.Messages {
				if message.ReplyTo == "read" && len(message.References) > 0 {
					arguments, err := json.Marshal(map[string]any{"id": message.References[0].ID, "offset": 0, "limit": 64})
					if err != nil {
						return core2.Response{}, err
					}
					return exampleToolCall(core2.ReadArtifact, "page", string(arguments)), nil
				}
			}
			return core2.Response{}, core2.ErrNotFound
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
	primary := core2.Binding{
		Model:  core2.Model{ID: "primary", Revision: "1", Context: 64_000, MaxOutputTokens: 2_000, SupportsTools: true},
		Client: client, Counter: core2.Token{},
	}
	secondary := core2.Binding{
		Model: core2.Model{ID: "secondary", Revision: "1", SupportsTools: true},
		Client: core2.ClientFunc(func(context.Context, core2.Request) (core2.Response, error) {
			return exampleAnswer("补充问题已回答。"), nil
		}),
	}
	store := core2.NewMemoryStore()
	artifacts := core2.NewMemoryArtifactStore()
	limits := core2.DefaultLimits()
	limits.QueueCapacity = 32
	var labelCalls atomic.Int32
	agent, err := core2.NewAgent(primary,
		core2.WithModels(secondary),
		core2.WithPrompt(core2.PromptFunc(func(_ context.Context, input core2.PromptContext) (core2.SystemPrompt, error) {
			return core2.SystemPrompt{Content: "你是项目助手，主要工作目录为 " + input.Workspace.Binding.WorkingDir, Version: "1"}, nil
		})),
		core2.WithSandbox(box), core2.WithWorkspace(workspace),
		core2.WithToolProvider(provider), core2.WithToolPolicy(policy),
		core2.WithAuthorizer(core2.AuthorizerFunc(func(_ context.Context, input core2.ToolAuthorization) (core2.Decision, error) {
			if input.Call.Name == "write_file" {
				return core2.Ask, nil
			}
			return core2.Allow, nil
		})),
		core2.WithStore(store), core2.WithLimits(limits),
		core2.WithCompactionMode(core2.CompactionLocalAsync),
		core2.WithOffload(artifacts, 256),
		core2.WithLabels(map[string]core2.LabelRenderer{
			core2.ToolOutputOffloaded: core2.LabelRendererFunc(func(label core2.Label) (string, error) {
				data, ok := label.Data.(core2.ToolOutputOffloadedData)
				if !ok {
					return "", core2.ErrInput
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
	source := core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		_, err := input.Enqueue(ctx, core2.QueuedMessage{
			ID: "review", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "审阅 notes.txt 并保存结论。"},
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
		_, err = input.EnqueueBatch(ctx, []core2.QueuedMessage{
			{ID: "follow-up", Priority: core2.Next, Value: core2.InputMessage{ModelID: "secondary", Message: core2.Message{Role: core2.User, Content: "原问题"}}},
			{ID: "withdraw", Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: "待撤回"}}},
		})
		if err != nil {
			return err
		}
		if err := agent.ReplacePending(ctx, "follow-up", core2.Message{Role: core2.User, Content: "补充说明项目结论。"}); err != nil {
			return err
		}
		if err := agent.CancelPending(ctx, "withdraw"); err != nil {
			return err
		}
		close(ready)
		return nil
	})
	dispatch := core2.DispatchFunc(func(ctx context.Context, notification core2.Notification) error {
		if notification.Event == nil {
			return nil
		}
		event := notification.Event
		switch event.Kind {
		case "ApprovalRequested":
			fmt.Println("写入等待审批。")
			// A real UI submits this decision from its approval handler.
			return agent.ResolveApproval(ctx, core2.ApprovalDecision{ID: event.Detail, Decision: core2.Allow})
		case "TurnFinished":
			if event.Message != nil {
				fmt.Println(event.Message.Content)
			}
		}
		return nil
	})
	if err := agent.Run(ctx, source, dispatch); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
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
		events, err := agent.Events(ctx, cursor, 16)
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
	if err := agent.UpdateToolPolicy(policy); err != nil {
		fmt.Println(err)
		return
	}

	// Another Agent restores the same session with its Store and artifact data.
	// Durable integrations supply persistent implementations of both stores.
	restored, err := core2.NewAgent(primary,
		core2.WithPrompt(core2.StaticPrompt("继续处理已有会话。")),
		core2.WithModels(secondary), core2.WithStore(store),
		core2.WithSandbox(box), core2.WithWorkspace(workspace),
		core2.WithToolProvider(catalog), core2.WithToolPolicy(policy),
		core2.WithOffload(artifacts, 256),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := restored.RunWithSession(ctx, agent.SessionID(), exampleSource("resume", "继续。"), nil); err != nil {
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

func exampleAnswer(content string) core2.Response {
	return core2.Response{Message: core2.Message{Role: core2.Assistant, Content: content}, FinishReason: core2.FinishStop}
}

func exampleToolCall(name, id, arguments string) core2.Response {
	return core2.Response{Message: core2.Message{Role: core2.Assistant, Calls: []core2.ToolCall{{ID: id, Name: name, Arguments: arguments}}}, FinishReason: core2.FinishTools}
}

func exampleSource(id, content string) core2.Source {
	return core2.SourceFunc(func(ctx context.Context, input core2.InputWriter) error {
		_, err := input.Enqueue(ctx, core2.QueuedMessage{ID: id, Value: core2.InputMessage{Message: core2.Message{Role: core2.User, Content: content}}})
		return err
	})
}

func exampleFileTools() (core2.Spec, core2.Spec) {
	read := core2.Spec{
		Definition: core2.ToolDefinition{Name: "read_file", Description: "Read a workspace file.", InputSchema: `{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`}, Version: "1",
		Run: func(ctx context.Context, call core2.CallContext, arguments json.RawMessage) (core2.Output, error) {
			var input struct{ Path string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return core2.Output{}, err
			}
			data, err := call.Sandbox.Files().ReadFile(ctx, call.Workspace.ResolvePath(input.Path))
			return core2.Output{Text: string(data)}, err
		},
	}
	write := core2.Spec{
		Definition: core2.ToolDefinition{Name: "write_file", Description: "Write a workspace file after approval.", InputSchema: `{"type":"object","properties":{"path":{"type":"string"},"text":{"type":"string"}},"required":["path","text"]}`}, Version: "1",
		Run: func(ctx context.Context, call core2.CallContext, arguments json.RawMessage) (core2.Output, error) {
			var input struct{ Path, Text string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return core2.Output{}, err
			}
			err := call.Sandbox.Files().WriteFile(ctx, call.Workspace.ResolvePath(input.Path), []byte(input.Text), 0o600)
			return core2.Output{Text: "written"}, err
		},
	}
	validate := func(arguments json.RawMessage) error {
		var input struct{ Path string }
		if err := json.Unmarshal(arguments, &input); err != nil {
			return err
		}
		if input.Path == "" {
			return core2.ErrInput
		}
		return nil
	}
	read.Validate, write.Validate = validate, validate
	return read, write
}
