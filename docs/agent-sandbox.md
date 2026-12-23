# Sandbox and Workspace

**English** | [简体中文](zh-CN/agent-sandbox.md) | [Documentation](README.md)

[Source](../agent/sandbox.go) · `github.com/sofiworker/keel/agent`

`Sandbox` combines a `FileSystem` and an optional `Executor`. File operations
and execution receive a context and use the resolved Workspace working
directory. `WorkspaceResolver` validates a Workspace and produces a
`WorkspaceBinding` with resource paths and Sandbox identity.

The package includes `MemoryFileSystem` and `LocalFileSystem`. The local
implementation is rooted with `os.Root`, and the memory implementation uses
slash-separated absolute paths. `NewSandbox` binds these capabilities to a
caller-owned Sandbox ID.

`WithWorkspace` configures a static workspace. `WithWorkspaceProvider` resolves
one dynamically per Session or preparation. `WithSessionWorkspace` overrides
the Agent workspace for a newly created Session. File tools and command
policies remain application-owned and can be supplied through `ToolProvider`.
