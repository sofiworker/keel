# Agent 示例

[English](../agent-examples.md) | **简体中文** | [文档目录](README.md)

可运行示例与根 `agent` 包放在一起。示例使用本地 fake Client 和内存组件，
不需要模型凭据或网络访问。

| 示例 | 源码 | 内容 |
| --- | --- | --- |
| 基础 Run | [example_test.go](../../agent/example_test.go) | Binding、Prompt、Source、工具循环、Dispatch 和 Session 接续 |
| Source 与 Chat | [example_sources_test.go](../../agent/example_sources_test.go) | 临时 Chat、文件/HTTP/topic Source、队列编辑和取消 |
| 压缩与流式输出 | [example_modes_test.go](../../agent/example_modes_test.go) | 本地/提供方压缩、流式增量和延迟工具结果 |
| Workspace | [example_workspace_test.go](../../agent/example_workspace_test.go) | 内存和本地文件系统、Workspace 解析与 Executor 绑定 |
| 综合示例 | [example_full_test.go](../../agent/example_full_test.go) | Store 恢复、策略、Label、offload 和事件重放 |

在仓库根目录执行全部示例。

```sh
go test ./agent -run Example -count=1 -v
```

API 说明见 [Agent SDK](agent.md)，实现说明见
[agent/README.md](../../agent/README.md)。当前没有被忽略的
`agent/examples` 目录，也没有独立的 runtime 或 tool 子包。
