# Agent 入口

[English](../agent-runner.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/agent.go) · `github.com/sofiworker/keel/agent`

当前没有独立的 `agent.Runner` 类型。根 `Agent` 就是执行器，提供 `Run`、
`RunWithSession`、`Chat`、`Checkpoint`、`Events`、`ResolveApproval`、
`ReportToolResult`、`CancelTurn`、`ReplacePending` 和 `CancelPending`。

使用 `Limits` 限制模型调用、工具调用、压缩次数和操作超时。使用 `Dispatch`
接收已提交事件与流式增量，使用 `Source` 提供输入，使执行循环不依赖 HTTP、
文件或消息代理。

完整调用见[Agent 执行](agent-runtime.md)和[Agent 示例](agent-examples.md)。
