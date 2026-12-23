# Agent entry points

**English** | [简体中文](zh-CN/agent-runner.md) | [Documentation](README.md)

[Source](../agent/agent.go) · `github.com/sofiworker/keel/agent`

There is no separate `agent.Runner` type. The root `Agent` is the execution
runner and exposes `Run`, `RunWithSession`, `Chat`, `Checkpoint`, `Events`,
`ResolveApproval`, `ReportToolResult`, `CancelTurn`, `ReplacePending` and
`CancelPending`.

Use `Limits` to bound model calls, tool calls, compactions and operation
timeouts. Use `Dispatch` for committed events and streaming deltas. Use
`Source` to provide input without coupling the loop to HTTP, files or a message
broker.

See [Agent execution](agent-runtime.md) and [Agent examples](agent-examples.md)
for complete calls.
