package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/sofiworker/keel/agent"
)

func ExampleWorkspaceProvider() {
	ctx := context.Background()
	files := agent.NewMemoryFileSystem()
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
	box, err := agent.NewSandbox("box", files, exampleExecutor{files: files})
	if err != nil {
		fmt.Println(err)
		return
	}
	catalog, err := agent.NewToolset(agent.Spec{
		Definition: agent.ToolDefinition{Name: "bash", InputSchema: `{"type":"object","properties":{"script":{"type":"string"}},"required":["script"]}`}, Version: "1",
		Run: func(ctx context.Context, call agent.CallContext, arguments json.RawMessage) (agent.Output, error) {
			var input struct{ Script string }
			if err := json.Unmarshal(arguments, &input); err != nil {
				return agent.Output{}, err
			}
			result, err := call.Sandbox.Executor().Exec(ctx, agent.ExecRequest{Script: input.Script, Dir: call.Workspace.WorkingDir})
			return agent.Output{Text: result.Stdout, IsError: result.ExitCode != 0}, err
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	var calls atomic.Int32
	runner, err := agent.NewAgent(agent.Binding{
		Model: agent.Model{ID: "executor", SupportsTools: true},
		Client: agent.ClientFunc(func(_ context.Context, request agent.Request) (agent.Response, error) {
			if calls.Add(1) == 1 {
				return exampleToolCall("bash", "execute", `{"script":"cat notes.txt"}`), nil
			}
			return exampleAnswer(request.Messages[len(request.Messages)-1].Content), nil
		}),
	}, agent.WithPrompt(agent.StaticPrompt("Read the project notes.")), agent.WithSandbox(box),
		agent.WithWorkspaceProvider(agent.WorkspaceProviderFunc(func(_ context.Context, input agent.WorkspaceContext) (agent.Workspace, error) {
			// Select using input.AgentID, SessionID or SandboxID. This provider
			// is also consulted before later model requests and tool execution.
			return agent.Workspace{ID: "project", Revision: "1", WorkingDir: "/project", Resources: []agent.ResourceBinding{{Name: "notes", Path: "/project/notes.txt"}}}, nil
		})),
		agent.WithWorkspaceResolver(agent.DefaultWorkspaceResolver{}),
		agent.WithToolProvider(catalog),
		agent.WithToolPolicy(agent.ToolPolicy{Available: []string{"bash"}, AlwaysLoaded: []string{"bash"}, Default: agent.Allow}),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := runner.Run(ctx, exampleSource("executor", "读取工作目录的 notes.txt"), examplePrintReplies()); err != nil {
		fmt.Println(err)
		return
	}
	snapshot, err := runner.Checkpoint(ctx)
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

type exampleExecutor struct{ files agent.FileSystem }

func (e exampleExecutor) Exec(ctx context.Context, request agent.ExecRequest) (agent.ExecResult, error) {
	if request.Script != "cat notes.txt" {
		return agent.ExecResult{ExitCode: 127, Stderr: "unsupported example command"}, nil
	}
	data, err := e.files.ReadFile(ctx, request.Dir+"/notes.txt")
	return agent.ExecResult{Stdout: string(data), Dir: request.Dir}, err
}

func ExampleNewLocalFileSystem() {
	ctx := context.Background()
	directory, err := os.MkdirTemp("", "keel-agent-example-*")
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
	files, err := agent.NewLocalFileSystem(directory)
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
	box, err := agent.NewSandbox("local", files, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	bound, err := (agent.DefaultWorkspaceResolver{}).Resolve(ctx, box, agent.Workspace{ID: "local", WorkingDir: "/"})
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
