# agent 审查入口

本包实现 [DESIGN.md](DESIGN.md) 的 Agent / Session / Turn / Context 主线。文件名沿用原 `core` 的职责名称。原执行环境职责采用讨论后的 `Sandbox`、`Executor` 和 `Workspace` 名称。

模型请求、绑定和调用记录的扩展类型暂时放在本包，复用已有的 Role、ToolCall 和 ToolDefinition。Message 沿用原 `core` 的 Content 字段。审查通过后可以决定是否拆分公共契约子包。

## 建议阅读顺序

| 文件 | 审查重点 |
| --- | --- |
| agent.go、prompt.go | NewAgent / New、依赖注入、Chat 与显式打开会话、每轮提示词快照 |
| queue.go、input.go、source.go | 通用 Queue、普通与优先插入、Source 主动写入、HTTP/文件/topic 适配 |
| session.go | Agent 持有的会话数据 |
| agent.go、loop.go | Agent 执行入口、唯一写入循环、先提交后执行、取消与即时输入、过期结果归属 |
| turn.go、tool_execution.go | 审批、自动授权、外部工具回填和 Session 状态推导 |
| context.go、compact.go、compaction_loop.go | 压缩快照、最新后缀合并、版本核对、提交后 Apply 和重新计量 |
| tool.go | 动态目录、Agent 工具清单、Session 加载选择和每次请求 Toolset |
| sandbox.go、workspace.go | 文件能力与执行器、Agent 在 Sandbox 内的工作目录及资源绑定 |
| offload.go、label.go、store.go | 自动 offload、可替换渲染、CAS 和操作去重、事件游标 |

## 接入方式

NewAgent 接收 Binding，并要求通过 WithPrompt 显式提供 Prompt。StaticPrompt 可以直接使用字符串，PromptFunc 可适配动态实现。Agent 持有当前 Session、Context、inputQueue、模型和工具依赖，负责整个执行循环。Session 保存会话数据，审批和 Turn 状态由 Agent 的循环统一提交。

调用 Agent.Run(ctx, source, dispatch) 直接开始执行。首次运行自动创建空会话，后续运行接续该 Agent 当前会话。Agent.NewSession(ctx, options...) 创建并选中会话，Agent.RunWithSession(ctx, sessionID, source, dispatch) 显式按 ID 读取存储并恢复。Agent.Chat 用临时状态运行一次输入，跳过 Store 读取和写入，返回后恢复 Agent 原有的会话与待处理输入。每个持久 Session 拥有独立的输入队列，切换 Session 不会转移未处理消息。Agent.SessionID 获取当前会话 ID，Agent.Checkpoint 和 Events 读取检查点及事件。取消、改单、审批和工具回填入口也在 Agent 上。可运行的完整示例在 example_test.go。

Source.Run 获取 InputWriter，获取消息后调用 Enqueue 或 EnqueueBatch。InputWriter 仅在对应的 Source.Run 生命周期内有效。Priority 默认 Normal，Next 在普通消息之前执行，Immediate 可以打断当前 Turn。同一批即时消息按顺序处理。InputMessage.ModelID 必须是已注册的模型，否则 Enqueue 返回 ErrModelBindingUnavailable。ReplacePending 和 CancelPending 只操作尚未取出的消息。Source 返回后循环关闭写入并排空已入队消息，外部审批和工具回填仍可通过 Agent 控制入口提交。Run 被取消时未处理的输入在进程内保留于对应 Session 的队列，下一次 Run 继续处理。队列不写入 Store，进程重启后的未确认消息由 Source 重新投递。

文件源读取 JSON Message 流，HTTPSource 接入应用现有 server，TopicSource 接收 Subscription 接口。FileSource 使用调用方提供的 reader，reader 的阻塞读取与关闭由调用方协调。HTTPSource 返回排队 ID；需要提交确认时，宿主可以在自定义输入消息中设置 InputMessage.Ack，在 TurnStarted 提交后确认。跨重启重投使用稳定的消息 ID 和持久 Store。

工具提供者每次模型调用前解析，Toolset 是一个可动态 Replace 的默认目录。ToolPolicy.Available 表达 Agent 可用工具，AlwaysLoaded 表达基础工具，Session.Loaded 保存 load_tools 请求的选择。UpdateToolPolicy 更新 Agent 共享策略，自动生成内部代次。Rules 可按具体参数判定 Allow、Deny 或 Ask，拒绝优先。缺少策略及 Authorizer 时默认拒绝业务工具调用。工具需要额外业务参数校验时提供 Spec.Validate，公共 JSON 校验会拒绝重复键和过深嵌套。

SDK 按同一模型响应中的调用顺序执行工具，每批全部结果回填后再生成。Output.Deferred 表示外部执行，ReportToolResult 带原 ExecutionID 和 CallID 回填。审批和结果提交可重报，冲突结果返回 ErrConflict。审批决定后工具策略若发生变更，该调用以 ErrApprovalStale 结果拒绝，模型需重新发起。等待审批或外部结果有期限。已开始的工具被取消后结果可能未知，SDK 不自动重放。恢复中的未知执行等待显式回填，已有审批沿用原 ID。

## Context 与压缩

公开常规配置只选择 WithCompactionMode 的原生、本地同步或本地异步。Context 持有 Compactor，本地模式默认复用当前模型 Client 执行独立摘要请求。WithCompactor 可作为扩展入口替换算法。

压缩调用和主模型分别保存 Usage。窗口计量覆盖组装后的 system、历史、label、工具 schema 和输出预留。本地预算默认在输入上限的 80% 触发，保留最近两个消息组以及当前用户指令。Token 是 JSON 字节数的保守估算器，用 Counter 注入模型特定的计量。已知模型窗口配上未知计量时，本地模式返回 ErrBudgetUnknown。

本地同步路径等待压缩候选，异步路径可在旧请求仍合规时继续模型调用。候选按覆盖组 ID 和内容摘要核对，随后合并最新后缀并重新计量。Store 提交新视图后才调用 Context.Apply。重复 Apply 或旧版本候选返回 ErrCompactionStale。超限请求等待已有任务或重新选择历史，压缩仍无法满足预算时结束本轮。只要模型设置了硬输入上限且计量未知，除提供方模式外都会返回 ErrBudgetUnknown。

原生模式由 Client 返回 NativeCompaction，或通过可选 ContextCompactingClient 调用显式端点。适配器返回序列化续接状态、确认的覆盖组和已消费消息。Context 清理已覆盖的请求正文，后续按该状态加未消费内容生成。原生窗口计量无法确认时保留 Unknown。SDK 不把压缩调用的 Usage 当作新窗口基准。模型适配器负责实现协议规定的有效输入计量和续接。

工具输出和超长输入文本自动写入 ArtifactStore，Context 保存引用和预览并通过 label 渲染。read_artifact 只允许读取本 Session 的可见引用，参数或读取错误作为工具错误结果返回给模型，不结束本轮。模型不支持工具时不做 offload，内容原样发送。WithLabels 可覆盖单个语义名称，其他使用默认 Renderer。原始会话事实保留在 Store，Context 中的模型投影独立更新。

## Sandbox 和 Workspace

Sandbox 暴露 FileSystem 和 Executor，容器、gbash、虚拟机和远端实现通过这些接口接入。包内提供 MemoryFileSystem、使用 os.Root 的 LocalFileSystem，以及组合外部 Executor 的 NewSandbox。具体模型 HTTP 协议、容器和 gbash 执行后端由调用方实现这些接口，本包没有引入新的依赖。

Workspace 是目录和资源描述。WorkspaceProvider 动态返回配置，WorkspaceResolver 验证它在所选 Sandbox 内的目录和资源，生成 WorkspaceBinding。Agent 通过 WithSandbox 和 WithWorkspace 注入，Session 可以显式覆盖工作区。文件工具以 WorkingDir 为相对路径基准，持久 shell 的 cd 属于 Executor 自身的 Session 状态。

## 存储和错误

MemoryStore 支持版本比较、OperationID 去重、历史消息与已结束 Turn 的不可改写检查，以及按 Seq 回读事件。它保存在进程内，持久恢复需注入实现 Store 的后端。共享模型、工具提供者和策略回调应支持并发与 context 取消。一个持久 Session 同时由一个运行实例推进，多实例冲突由 Store 拒绝。

普通模型和工具业务失败体现在 Checkpoint.Turns 的状态与 Failure，Run 可以继续处理后续输入。模型返回 FinishLength 或 FinishFiltered 时，失败 Turn 仍会保留 ModelCall 的结束原因、Usage 和 ActualModel。存储失败返回 ErrCheckpoint，并停止启动后续外部操作。取消后给保存中断状态一个独立的有界期限。Dispatch 使用独立缓冲，不阻塞执行循环：事件全部保留并按序投递，流式增量最多缓冲 Limits.QueueCapacity 条，消费方落后时丢弃增量并让 Run 返回 ErrDispatchLagged。投递失败与执行错误一起返回，已提交事件可用 Events 按游标回读。

## 可运行调用范本

所有示例使用本地模拟 Client，无需网络或模型密钥，并通过 `Output` 校验执行结果。

| 文件 / 入口 | 展示的调用与交互 |
| --- | --- |
| [example_test.go](example_test.go) / `ExampleAgent_Run` | 组装模型与 Client、动态 Prompt、Sandbox 与 Workspace、动态工具目录和审批策略、Store、Limits、压缩模式、offload 与自定义 Label；Source 批量入队、优先级、修改与撤回；Dispatch 审批回填；快照、事件游标、工具清单调整和显式恢复会话 |
| [example_modes_test.go](example_modes_test.go) | 实际触发本地同步 / 异步压缩；原生压缩后的续接状态与增量请求；显式原生压缩端点；流式输出；外部工具结果回填；Immediate 中断当前 Turn |
| [example_sources_test.go](example_sources_test.go) | 临时 Chat、Turn 失败检查、文件 / HTTP / topic 消息注入、稳定 ID 去重与 Ack、取消运行中的 Turn，以及通用 Queue 的批量插入、优先级、修改、删除和关闭后排空 |
| [example_workspace_test.go](example_workspace_test.go) | 动态 WorkspaceProvider、工作目录与命名资源解析、共享文件系统的 Executor 接入，以及本地目录作为 Sandbox 文件系统 |

综合范本配置本地异步压缩，具体触发与生效过程由 `ExampleAgent_Run_compaction` 单独展示。Executor 范本是用于说明契约的简单实现；实际 gbash、容器或远程执行器通过相同接口注入。

执行全部范本：`go test ./agent -run Example -count=1`。只运行综合范本：`go test ./agent -run '^ExampleAgent_Run$' -v`。

## 验证

相关检查使用 `go test ./agent` 和 `go vet ./agent`。测试覆盖动态加载、审批状态同步、即时打断、Source 去重、压缩的候选与生效、原生暂停和显式端点、流式输出、offload 渲染，以及内存和本地工作区。

本次验证在 Go 1.25.12 和 Go 1.27.1 上运行相关测试。执行所有权修正后的测试覆盖 Agent 直接启动、接续会话、按 ID 恢复以及并发入口互斥，语句覆盖率为 77.2%。go vet、独立 staticcheck、errcheck 和 ineffassign 均通过。go mod tidy -diff 未发现依赖变化，已有 go.sum 仅行尾格式不同。

当前环境没有 make，golangci-lint 离线构建缺少缓存依赖。race 检查因环境未启用 cgo 且缺少 C 编译器而未完成。具体模型协议、容器和 gbash 后端通过接口接入，持久 Store 和 ArtifactStore 也由集成方提供。
