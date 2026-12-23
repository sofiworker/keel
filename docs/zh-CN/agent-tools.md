# 工具

[English](../agent-tools.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/tool.go) · `github.com/sofiworker/keel/agent`

`Spec` 描述工具名称、JSON 对象 Schema、版本和 Handler。`Toolset` 是可并发替换
的工具目录。`ToolProvider` 可以按 Session、Turn、Workspace 和模型请求动态解析
目录。

`ToolPolicy` 控制工具可用性和加载方式。`ToolAuthorizer` 可以针对具体调用允许、
拒绝或要求审批。拒绝会生成带错误标记的工具消息。审批决定不可修改，工具策略
版本改变后，原审批会失效。

Handler 接收 `CallContext`，其中包含 Session、Turn、Call、Execution ID 以及当前
Sandbox 和 Workspace。Handler 可以返回 `Output{Deferred: true}`，由 Agent 外部
完成工作，再用相同 Execution ID 调用 `ReportToolResult`。同一模型响应中的工具
调用按返回顺序执行。

包提供工具契约、授权和 Sandbox 能力，但没有通用的模型专用文件工具构造器。应用
可以用自己的 `Spec` 暴露 Sandbox 能力。
