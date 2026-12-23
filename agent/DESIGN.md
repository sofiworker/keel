# Agent SDK 实现设计

本文说明根 `agent` 包当前的实现结构和运行边界。公共契约以源码和
[实现指南](README.md)为准，本文不定义额外 API。

## 包与状态归属

| 组件 | 职责 |
| --- | --- |
| `Agent` | 持有模型绑定、Prompt、工具策略、Sandbox、Store 和当前执行状态，协调入口与唯一的状态提交循环。 |
| `Session` / `Checkpoint` | `Session` 是 Agent 内部持有的会话状态。`Checkpoint` 是 Store 读取和提交的状态快照，包含 Turn、Context、审批、工具结果、压缩记录和事件位置。 |
| `Turn` | 记录一条输入从准备、模型调用、工具执行到完成、失败或中断的过程。模型调用保存请求摘要、工具版本、实际模型、Usage 和结束原因。 |
| `Context` | 维护模型可见的历史投影、提示词、续接状态及版本。每次模型调用前生成独立的 `Request` 和输入计量。 |
| `Queue[InputMessage]` | 暂存待处理输入，按优先级调度。每个持久 Session 在当前进程内拥有自己的队列。 |
| `Store` | 通过 `SessionReader`、`SessionWriter`、`EventReader` 组合会话读写与事件读取能力。内置 `MemoryStore` 不提供进程重启后的持久性。 |

模型协议适配器实现 `Client`，工具由 `Spec`、`ToolProvider` 或 `Toolset` 提供。包不绑定具体模型供应商协议，也不包含通用文件或 Shell 工具构造器。

## Agent 与 Session 生命周期

`New` 接收默认 `Binding`，调用方必须通过 `WithPrompt` 显式注入 Prompt。`NewSession(ctx, options...)` 先创建 Store 记录，成功后才将 Session 选为当前会话。Session 选项可通过 `WithSessionModel` 和 `WithSessionWorkspace` 指定模型及 Workspace。

| 入口 | 行为 |
| --- | --- |
| `Run` | 首次调用时创建 Session，之后继续当前 Session。 |
| `RunWithSession` | 从 Store 按 ID 加载 Session，再启动输入源。 |
| `Chat` | 创建临时状态执行一次输入，不读写 Store；结束后恢复 Agent 原有 Session、Context 和待处理输入。 |
| `NewSession` | 创建并选中持久 Session，不启动输入源。 |

一个 Agent 同一时间只允许一个执行入口。输入队列按 Session ID 绑定，切换会话不会把一个 Session 的未处理消息交给另一个 Session。队列只存在于进程内，Store 不保存尚未开始 Turn 的待处理消息。进程重启后需由输入源重新投递未确认消息，已提交输入可通过稳定 ID 去重。

## 输入、队列和确认

`Source.Run` 在独立任务中执行，并通过 `InputWriter` 写入当前 Session 的队列。该写入器仅在对应的 `Source.Run` 生命周期内有效，Source 返回后不得继续复用。HTTP、文件、Channel 和 Topic 输入源均适配同一契约。

`Normal` 按先进先出处理，`Next` 先于普通输入处理，`Immediate` 可中断当前 Turn。同批即时消息按队列顺序处理。`ReplacePending` 和 `CancelPending` 仅适用于仍在队列中的消息。Source 返回后队列关闭写入并排空已入队消息。

输入 ID 在 Turn 开始时写入 Checkpoint。可选的 `InputMessage.Ack` 在 `TurnStarted` 提交之后异步调用。重复投递已接受的 ID 会复用原结果并确认；同一 ID 携带不同内容会报冲突。取消 Run 后，尚未取出的消息仍留在该 Session 的进程内队列，后续 Run 可以继续处理。

## 执行循环与提交

`loop.go` 中的循环是会话状态的唯一写入者。Source、模型、授权器、工具和压缩器可以在工作任务中执行，结果带有 Turn 和操作标识回到循环。循环检查结果仍属于当前操作后，按顺序准备下一步并提交 Checkpoint。

主要执行路径如下。

1. 从输入队列取出一条消息，确定本轮模型绑定并提交 `TurnStarted`。
2. 构建提示词、Workspace、工具快照和 Context 请求，计算有效输入预算。
3. 提交模型调用记录后调用 `Client.Generate`，或在启用流式输出时调用 `StreamClient`。
4. 对工具调用按模型返回顺序逐个授权和执行。先提交工具开始状态，再调用 Handler。
5. 保存工具结果并重建下一次请求，直到模型返回最终答案或本轮失败。

状态变更由 `Store.Commit` 以期望修订号提交 Checkpoint 和事件。提交失败包装为 `ErrCheckpoint`，循环停止继续启动外部工作。Store 的原子性不涵盖模型供应商或工具副作用，调用方仍需为外部操作设计幂等和恢复策略。

模型和工具的业务失败记录在 Turn 状态及 `Failure` 中，Run 可以继续处理后续输入。模型以 `FinishLength` 或 `FinishFiltered` 结束时，Turn 记为失败；模型结束原因、`ActualModel` 和 Usage 保留在 `ModelCall`。取消活动 Turn 时会在有界独立期限内提交中断状态，迟到的工作结果不会推进新的 Turn。

## 模型请求与 Context

`Binding` 将 `Model`、`Client` 和可选 `Counter` 组合起来。Session 固定逻辑模型 ID 和版本，Turn 使用该绑定。`Prompt.Build` 在每轮准备时执行一次，提示词快照保存在 Turn 中；同一 Turn 的后续工具调用复用该快照。

Context 请求包含提示词、历史消息、Label 渲染结果、工具定义和可选续接状态。默认 `Token` 根据序列化请求作保守估算，应用可注入模型专用 `Counter`。当模型声明了硬输入上限且计量未知时，非提供方压缩模式会返回 `ErrBudgetUnknown`。

压缩通过 `WithCompactionMode` 选择。

| 模式 | 行为 |
| --- | --- |
| `CompactionDisabled` | 不执行压缩，仍按可用模型限制检查请求预算。 |
| `CompactionProvider` | 使用模型原生压缩或 `ContextCompactingClient` 能力及其续接状态。 |
| `CompactionLocalSync` | 等待本地 `Compactor` 完成后再继续模型请求。 |
| `CompactionLocalAsync` | 在旧请求仍符合预算时允许模型请求和压缩候选并行；应用候选前核对覆盖范围并重新计量。 |

本地压缩未注入 Compactor 时默认用当前模型 Client 执行独立摘要请求。压缩候选需与被覆盖的 Context 分组匹配后才可提交。大文本和 Part 可由 `ArtifactStore` offload；模型支持工具时，SDK 提供受当前 Session 引用范围约束的 `read_artifact`。

## 工具授权与恢复

每次模型调用前解析工具快照并保存工具定义及版本。SDK 校验工具调用 ID、参数和名称，再结合 `ToolPolicy` 与可选 `ToolAuthorizer` 作出允许、拒绝或等待审批的决定。缺少允许策略和授权器时，业务工具调用默认拒绝。拒绝和工具业务错误会作为工具结果交回模型。

返回 `Output{Deferred: true}` 的 Handler 将执行交给宿主。宿主需使用原 `ExecutionID` 调用 `ReportToolResult`。审批记录和执行记录保存在 Checkpoint 中，恢复时不会自动重放结果未知的外部副作用。审批过期或策略变化时按拒绝路径处理。

`Sandbox` 提供文件系统和可选 `Executor` 能力。Workspace 在 Session 创建或 Turn 准备时解析到 Sandbox 绑定。具体文件工具、命令策略和隔离环境由应用注入。

## Store、事件与验证

`MemoryStore` 实现修订比较、操作 ID 去重、不可改写历史检查和事件序号。生产持久化由应用实现 `Store`，并保持 Checkpoint 与事件的原子提交语义。`Events` 可按序号读取已提交事件。

`Dispatch` 消费已提交事件和可选流式增量。通知缓冲不会让执行循环等待消费者，事件保留有序投递，超过缓冲上限时允许丢弃流式增量，并使 Run 返回 `ErrDispatchLagged`。已提交事件仍可通过 `Events` 回读。

可运行示例位于 `example_test.go`、`example_sources_test.go`、`example_modes_test.go`、`example_workspace_test.go` 和 `example_full_test.go`。相关测试覆盖会话恢复、并发入口、队列和 Source 生命周期、模型结束原因、工具授权、压缩与 Sandbox。
