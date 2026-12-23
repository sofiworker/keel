# Agent SDK

[English](../agent.md) | **简体中文** | [文档目录](README.md)

SDK 位于根 Go 包 `github.com/sofiworker/keel/agent`。当前没有
`agent/core`、`agent/runtime`、`agent/model` 或 `agent/tool` 子包。
实现说明见 [agent/README.md](../../agent/README.md)，设计说明见
[agent/DESIGN.md](../../agent/DESIGN.md)。

## 执行入口

通过 `Binding` 和显式 `Prompt` 创建 Agent。

```go
runner, err := agent.New(
    agent.Binding{Model: model, Client: client},
    agent.WithPrompt(agent.StaticPrompt("请简短回答。")),
)
if err != nil {
    return err
}
err = runner.Run(ctx, agent.PromptsSource("你好"), dispatch)
```

`Run` 第一次调用时创建持久 Session，后续调用继续当前 Session。
`NewSession` 只创建并选中 Session，不执行输入。`RunWithSession` 按 ID 加载
已保存的 Session。`Chat` 执行一次临时请求，不读取或写入 Store。

Agent 负责执行循环，并记录 Turn、模型调用、工具执行、审批、Context 快照、
压缩记录、Artifact 和有序事件。取消 Run 后，尚未取出的输入保留在原 Session
队列中。使用 `RunWithSession` 切换 Session 时，各 Session 的队列相互隔离。
待处理队列只保存在内存中，不写入 Checkpoint。进程重启后，Source 应重新投递
尚未确认的输入。`InputWriter` 只在对应的 `Source.Run` 执行期间有效。

## 模型与输入契约

`Model`、`Binding`、`Client`、`Request` 和 `Response` 是与厂商无关的契约，
应用通过 `Client` 注入具体模型协议。模型特定的输入计量通过 `Counter` 提供，
未注入时使用保守的 JSON 字节估算。`StreamClient` 提供流式输出，`ClientHook`
用于装饰请求和响应。

输入源包括 `SourceFunc`、`MessagesSource`、`PromptsSource`、`FileSource`、
`ChanSource`、`TextChanSource`、`TopicSource` 和 `HTTPSource`。`Dispatch` 接收
已提交事件及可选的流式增量。`Events` 按序号读取已提交事件，支持重放。

## 工具与环境

`Spec` 和 `Toolset` 定义动态工具。`ToolPolicy` 和 `ToolAuthorizer` 控制工具可用性、
自动授权和人工审批。延迟工具返回 `ExecutionID`，完成后通过
`ReportToolResult` 回填结果。

`Sandbox` 暴露受控的 `FileSystem` 与 `Executor`。包内提供内存和本地文件系统，
文件工具和命令策略由应用通过 `ToolProvider` 提供。

## Context 与存储

`Context` 在每次模型调用前组装请求、计量有效输入、渲染标签，并支持本地或模型
提供方压缩。较大的文本和 Part 可以写入 `ArtifactStore`。模型支持工具时，SDK
通过 `read_artifact` 提供按页读取能力。

`MemoryStore` 提供读取复制、修订检查、操作去重和事件历史。持久化由应用实现
`Store` 接口。Store 创建或提交失败会停止外部操作，创建失败时不会把不存在于
Store 的 Session 留在 Agent 内存中。

详见 [Agent 示例](agent-examples.md)、[模型契约](agent-model.md)、
[Context](agent-context.md)、[工具](agent-tools.md)、[Sandbox](agent-sandbox.md)
和[会话存储](agent-session.md)。
