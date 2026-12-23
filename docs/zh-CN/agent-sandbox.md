# Sandbox 与 Workspace

[English](../agent-sandbox.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/sandbox.go) · `github.com/sofiworker/keel/agent`

`Sandbox` 组合 `FileSystem` 和可选的 `Executor`。文件操作和执行器都接收 Context，
并以解析后的 Workspace 工作目录为基准。`WorkspaceResolver` 校验 Workspace，
生成带资源路径和 Sandbox 身份的 `WorkspaceBinding`。

包内提供 `MemoryFileSystem` 和 `LocalFileSystem`。本地实现使用 `os.Root` 限制根目录，
内存实现使用以斜杠分隔的绝对路径。`NewSandbox` 将这些能力绑定到调用方提供的
Sandbox ID。

`WithWorkspace` 配置静态 Workspace。`WithWorkspaceProvider` 在 Session 创建或准备
请求时动态解析。`WithSessionWorkspace` 为新建 Session 覆盖 Agent Workspace。文件
工具和命令策略仍由应用负责，可通过 `ToolProvider` 提供。
