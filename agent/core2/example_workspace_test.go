package core2_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/sofiworker/keel/agent/core2"
)

func ExampleWorkspaceProvider() {
	ctx := context.Background()
	files := core2.NewMemoryFileSystem()
	if err := files.MkdirAll(ctx, "/project", 0o755); err != nil {
		fmt.Println(err)
		return
	}
	if err := files.WriteFile(ctx, "/project/notes.txt", []byte("same filesystem"), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	// This tiny backend only implements the example command. A gbash,
	// container or remote adapter implements the same Executor interface.
	box, err := core2.NewSandbox("box", files, exampleExecutor{files: files})
	if err != nil {
		fmt.Println(err)
		return
	}
	catalog, err := core2.NewToolset(core2.Spec{
		Definition: core2.ToolDefinition{Name: "bash", InputSchema: `{"type":"object","properties":{"script":{"type":"string"}},"required":["script"]}`}, Version: "1",
		Run: func(ctx context.Context, call core2.CallContext, arguments json.RawMessage) (core2.Output, error) {
			var input struct{ Script string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return core2.Output{}, err
			}
			result, err := call.Sandbox.Executor().Exec(ctx, core2.ExecRequest{Script: input.Script, Dir: call.Workspace.WorkingDir})
			return core2.Output{Text: result.Stdout, IsError: result.ExitCode != 0}, err
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	var calls atomic.Int32
	agent, err := core2.NewAgent(core2.Binding{
		Model: core2.Model{ID: "executor", SupportsTools: true},
		Client: core2.ClientFunc(func(_ context.Context, request core2.Request) (core2.Response, error) {
			if calls.Add(1) == 1 {
				return exampleToolCall("bash", "execute", `{"script":"cat notes.txt"}`), nil
			}
			return exampleAnswer(request.Messages[len(request.Messages)-1].Content), nil
		}),
	}, core2.WithPrompt(core2.StaticPrompt("Read the project notes.")), core2.WithSandbox(box),
		core2.WithWorkspaceProvider(core2.WorkspaceProviderFunc(func(_ context.Context, input core2.WorkspaceContext) (core2.Workspace, error) {
			// Select using input.AgentID, SessionID or SandboxID. This provider
			// is also consulted before later model requests and tool execution.
			return core2.Workspace{ID: "project", Revision: "1", WorkingDir: "/project", Resources: []core2.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}}}, nil
		})),
		core2.WithWorkspaceResolver(core2.DefaultWorkspaceResolver{}),
		core2.WithToolProvider(catalog),
		core2.WithToolPolicy(core2.ToolPolicy{Available: []string{"bash"}, AlwaysLoaded: []string{"bash"}, Default: core2.Allow}),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := agent.Run(ctx, exampleSource("executor", "读取工作目录的 notes.txt"), examplePrintReplies()); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := agent.Checkpoint(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	resource, err := snapshot.WorkspaceBinding.Resource("notes")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("工作目录:", snapshot.WorkspaceBinding.WorkingDir)
	fmt.Println("关联资源:", resource)
	// Output:
	// same filesystem
	// 工作目录: /project
	// 关联资源: /project/notes.txt
}

type exampleExecutor struct{ files core2.FileSystem }

func (e exampleExecutor) Exec(ctx context.Context, request core2.ExecRequest) (core2.ExecResult, error) {
	if request.Script != "cat notes.txt" {
		return core2.ExecResult{ExitCode: 127, Stderr: "unsupported example command"}, nil
	}
	data, err := e.files.ReadFile(ctx, request.Dir+"/notes.txt")
	return core2.ExecResult{Stdout: string(data), Dir: request.Dir}, err
}

func ExampleNewLocalFileSystem() {
	ctx := context.Background()
	directory, err := os.MkdirTemp("", "keel-core2-example-*")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		if err := os.RemoveAll(directory); err != nil {
			fmt.Println(err)
		}
	}()
	// In an application, directory can be the selected project directory.
	// Sandbox paths use slash-separated names relative to that root.
	files, err := core2.NewLocalFileSystem(directory)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() {
		if err := files.Close(); err != nil {
			fmt.Println(err)
		}
	}()
	if err := files.WriteFile(ctx, "/notes.txt", []byte("local file"), 0o600); err != nil {
		fmt.Println(err)
		return
	}
	box, err := core2.NewSandbox("local", files, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	bound, err := (core2.DefaultWorkspaceResolver{}).Resolve(ctx, box, core2.Workspace{ID: "local", WorkingDir: "/"})
	if err != nil {
		fmt.Println(err)
		return
	}
	data, err := box.Files().ReadFile(ctx, bound.ResolvePath("notes.txt"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(data))
	// Output: local file
}
