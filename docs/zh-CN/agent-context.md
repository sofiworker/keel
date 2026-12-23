# 模型 Context

[English](../agent-context.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/context.go) · `github.com/sofiworker/keel/agent`

`Context` 在每次模型调用前构建冻结的 `Request`，组合系统 Prompt、历史分组、
Label、工具定义和续接状态。`PreparedRequest` 包含请求、`Measurement`、有效
输入硬限制和 SHA-256 请求摘要。

当 JSON 字节估算不够准确时，通过 `Binding.Counter` 注入模型特定的计量器。
未注入时使用保守的 `Token` 估算。模型声明了硬输入上限但计量未知时，除提供方
压缩模式外，其他模式都会返回 `ErrBudgetUnknown`。

`CompactionDisabled`、`CompactionProvider`、`CompactionLocalSync` 和
`CompactionLocalAsync` 选择压缩路径。本地压缩使用 `Compactor`，提供方压缩使用
`ContextCompactingClient` 与可序列化的 `ContinuationState`。候选会按完整覆盖分组
核对后才应用。

较大的消息内容和 Part 可以写入 `ArtifactStore`，Context 保留引用和预览。模型
支持工具时，SDK 加入 `read_artifact`，并限制它只能读取当前 Session 可见的引用。
