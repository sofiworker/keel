# Tools

**English** | [简体中文](zh-CN/agent-tools.md) | [Documentation](README.md)

[Source](../agent/tool.go) · `github.com/sofiworker/keel/agent`

`Spec` describes a tool name, JSON object schema, version and handler.
`Toolset` is a concurrency-safe replaceable catalog. `ToolProvider` can resolve
a catalog per Session, Turn, workspace and model request.

`ToolPolicy` controls which tools are available and loaded. `ToolAuthorizer`
can allow, deny or request approval for a specific call. Denied calls become
tool error messages. Approval decisions are immutable and become stale when
the policy revision changes.

A handler receives `CallContext`, including Session, Turn, Call and Execution
IDs plus the current Sandbox and Workspace. A handler can return
`Output{Deferred: true}` for work completed outside the Agent loop. The host
then calls `ReportToolResult` with the same Execution ID. Tool calls execute in
the order returned by a model response.

The package defines tool contracts but does not ship model-specific or
general-purpose file tool constructors. Applications can expose Sandbox
capabilities through their own `Spec` values.
