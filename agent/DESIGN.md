# 基于 agent/core 的 SDK 设计草案

## 1. 现有骨架与职责

`Agent` 是运行主体，持有 Source、inputQueue、Session、Context、模型和工具依赖。`Session` 保存会话历史与状态，`Turn` 表示一轮执行。`loop.go` 中的 Agent 循环统一推进状态与提交历史。

本文执行所有权已按 core 主线修正。公开入口为 Agent.Run、Agent.RunWithSession 和 Agent.Chat，审批、取消和队列控制也位于 Agent。下文早期的 Session.Run、Agent.NewSession 和 Agent.OpenSession 签名由这些入口取代，创建及恢复步骤在 Agent 内完成。具体可运行契约见 core2/README.md 和 core2/example_test.go。

| 现有文件 | 建议落点 |
| --- | --- |
| `agent.go` | `Agent` 持有默认 Model/Client、提示词、运行时工具提供者、上下文策略与存储接口。SDK 入口根据各自的契约决定是否读取会话历史，并把准备好的状态交给运行循环。 |
| `session.go`、`loop.go` | `Session.Run` 启动注入的 `Source`，循环消费 `inputQueue`。循环持有活动 Turn、待处理调用和最新历史版本，负责所有有序提交。 |
| `turn.go` | 保存本轮输入、实际模型绑定、每次模型请求的工具快照以及模型和工具执行进度。根据模型结束原因产生下一步操作，由 Session 执行和提交。 |
| `source.go`、`input.go` | `source.go` 定义生产者接口。HTTP、文件、topic client 读取消息后写入 `inputQueue`。`input.go` 定义输入调度和控制，底层复用通用队列。 |
| `queue.go` | 定义通用的 `Queue[T]`。输入队列、异步模型响应和 Dispatch 链路的缓冲可各自使用一份实例。 |
| `prompt.go` | 定义 `Prompt` 接口和静态实现。Agent 注入提示词提供者，Turn 开始时构建提示词快照，Context 负责纳入请求、计量和刷新。 |
| `context.go` | 从 SDK 入口提供的起始状态构造运行时 `Context`。运行期间由循环随已提交记录增量更新，每次模型调用前生成冻结视图。 |
| `model.go`、`client.go` | `Model` 描述模型能力与默认生成参数。模型 Client 调用完整请求并返回归一化响应。现有 HTTP `Do` 属于具体模型适配器。 |
| `token.go`、`compact.go` | `Token` 演进为计量请求有效输入的计数器。`compact.go` 定义 `Compactor` 实现接口，SDK 为本地模式装配默认实现。 |
| `tool.go`、`sandbox.go`、`workspace.go` | 工具绑定模型描述和执行实现。Sandbox 提供文件及命令能力，Workspace 描述 Agent 在其中的工作目录和关联资源。原 `venv.go` 的执行职责收敛到 Executor。 |
| `message.go`、`store.go` | 消息描述模型可见内容。Store 以 Session ID 加载和提交会话事实，供恢复与审计。 |
| `dispatch.go` | 把已提交事件和模型流式增量交给 CLI、文件或 SSE，输出消费速度独立于 Session 写入。 |

优先修正的接线问题有四个。`NewTurn()` 自建 Client，绕过 Agent 的配置。`Run()` 以 `session == nil` 判新旧会话，而构造器已填充该字段，加载占位也在消费循环里。`Turn.Run()` 反复发送同一条消息，缺少按 `FinishReason` 推进的条件。`Context` 将历史切片和异步消息队列同时作为输入，压缩写回也可能抢在新消息之后覆盖旧快照。 [Agent](agent.go#L17) · [Turn](turn.go#L14) · [Context](context.go#L5)

`agent/core` 组装会话和运行循环，复用 `agent/model`、`agent/message`、`agent/tool` 已有的公共类型。模型适配器实现 `model.Client`，存储实现 Core 的读写接口，工具适配器提供 `tool.Spec`，这些适配器在应用入口注入。保留现有 `agent.Run` 的外部工具交互方式作为兼容入口，新增的 Session API 使用 Core 自己管理的工具执行。两边共享请求、消息和工具类型，避免同一条消息要经过两套定义。

## 2. SDK 入口与生命周期

每个公开入口定义自己的会话语义，包括是否使用已有 Session、何时读取历史，以及指定的会话不存在时如何处理。下面的 `NewSession` 和 `OpenSession` 是用于说明创建与恢复语义的候选签名。单次对话和显式指定会话的便捷入口也可以复用同一执行循环，具体方法名和签名仍待定。 [首次加载规则](#首次加载由-sdk-入口定义)

```go
type Source interface {
    Run(ctx context.Context, input InputWriter) error
}

type SourceFunc func(context.Context, InputWriter) error

func (f SourceFunc) Run(ctx context.Context, input InputWriter) error {
    return f(ctx, input)
}

type InputMessage struct {
    Message  message.Message
    ModelID  string
    Ack      func(context.Context) error
}

type QueuedMessage = QueueItem[InputMessage]
type InputWriter = QueueWriter[InputMessage]

type PendingInputEditor interface {
    ReplacePending(ctx context.Context, messageID string, msg message.Message) error
    CancelPending(ctx context.Context, messageID string) error
}

func New(binding model.Binding, opts ...Option) (*Agent, error)

func (a *Agent) Run(ctx context.Context, source Source, dispatch Dispatch) error
func (a *Agent) RunWithSession(ctx context.Context, id SessionID, source Source, dispatch Dispatch) error
func (a *Agent) Chat(ctx context.Context, msg Message) (Snapshot, error)
func (a *Agent) SessionID() SessionID
func (a *Agent) ReplacePending(ctx context.Context, messageID string, msg message.Message) error
func (a *Agent) CancelPending(ctx context.Context, messageID string) error
func (a *Agent) CancelTurn(ctx context.Context, id TurnID) error
func (a *Agent) Snapshot(ctx context.Context) (Snapshot, error)
func (a *Agent) Events(ctx context.Context, after EventSeq, limit int) ([]Event, error)
func (a *Agent) ResolveApproval(ctx context.Context, decision ApprovalDecision) error
func (a *Agent) ReportToolResult(ctx context.Context, result ToolReport) error
```

| 配置位置 | 字段和生命周期 |
| --- | --- |
| `New` 参数 | 默认 `model.Binding`。构造时验证模型 ID、窗口与输出预留的关系、能力配置和 Client。 |
| Agent `Option` | `WithModels`、`WithPrompt`、`WithToolProvider`、`WithStore`、`WithSandbox`、`WithWorkspace`、`WithWorkspaceProvider`、`WithAuthorizer`、`WithCompactionMode`、`WithLabels`、`WithLimits`。构造时选择静态工作区或动态 Provider，运行时的工具配置和环境能力可以更新。共享组件支持并发，会话入口默认使用内存 Store。 |
| `SessionOption` | `WithSessionModel` 选择 Agent 注册的模型绑定，`WithSessionWorkspace` 显式选择工作区，另可设置宿主关联信息。配置与 Session ID 一起记录。 |
| `QueuedMessage` | 用户消息、稳定 ID、优先级、可选 `ModelID` 和可选交付确认函数。优先级零值为 `Normal`，模型覆盖只作用于本轮。 |
| `Run` 参数 | 调用方传入 Session 专用的 `Source` 和可选的 `Dispatch`。Session 在独立任务中运行 Source，并传给它 `inputQueue` 的写入接口。HTTP 单个请求的 context 用于本次写入，Session 使用自己的运行 context。 |

### Source 契约与适配器

```text
HTTP handler / 文件读取器 / topic 订阅 client
    → Source.Run 使用 InputWriter 入队
    → Session 的 inputQueue
    → Session 循环按调度顺序取出消息
    → 开始 Turn 并更新 Context
```

`Source.Run` 是生产者执行入口。client 负责获取和解码消息，获取到一条就调用 `Enqueue`，已有一批就可以调用 `EnqueueBatch`。Session 创建并持有队列，Source 可以并发写入，Session 循环是唯一消费者。SDK 可以提供三种默认适配器，也可以注入应用自己的实现。需要合并多个来源时，由宿主组合这些生产者并区分其消息 ID。首次是否读取会话历史由 SDK 入口的契约决定。

| 适配器 | 如何写入队列 | 结束与确认 |
| --- | --- | --- |
| HTTP | Handler 将请求解码后调用所属 Session 的 `InputWriter`，多个请求可以并发写入同一队列。 | `Run` 在该 Session 的接收端关闭时结束。单个请求可返回排队 ID，也可等 `Ack` 再返回已提交状态。 |
| 文件 | client 读取一条或一批记录后直接入队。 | 文件读尽后返回 `nil`。需要断点恢复时，在确认后更新记录位置。 |
| topic 订阅 | client 在收到订阅记录后直接入队，并用稳定的消息 ID 标识重投。 | Session 提交后才确认。以分区 offset 确认的适配器按连续已确认的区间推进 offset。 |

### 通用 Queue 与 inputQueue

建议用泛型数据结构 `Queue[T]`，并按使用方需要暴露写入、取出或待处理项编辑能力。队列项保存 ID、优先级和类型化的值。消息角色、模型参数、结束原因、交付确认等字段由各自的值类型表达。队列负责容量、同优先级 FIFO、批处理、并发修改与取出的边界，以及关闭后排空。

```go
type QueueItem[T any] struct {
    ID       string
    Priority Priority
    Value    T
}

type QueueWriter[T any] interface {
    Enqueue(ctx context.Context, item QueueItem[T]) (string, error)
    EnqueueBatch(ctx context.Context, items []QueueItem[T]) ([]string, error)
}

type QueueReader[T any] interface {
    Dequeue(ctx context.Context) (QueueItem[T], error)
    DequeueBatch(ctx context.Context, limit int) ([]QueueItem[T], error)
}

type Priority uint8

const (
    Normal Priority = iota
    Next
    Immediate
)
```

`Queue[T]` 的单条和批量取出遵循相同顺序。阻塞读取等到至少一项可用，批量取出再按上限带走当前已就绪的项。循环若还需要等待其他信号，可监听队列可读通知并尝试非阻塞取出。按 ID 替换值或移除项只作用于仍在队列中的记录，并和取出操作共享同步边界。队列只比较优先级，`Immediate` 的打断含义由 Session 解释。

| 队列实例 | 值类型与消费者 | 使用方式 |
| --- | --- | --- |
| `inputQueue` | `Queue[InputMessage]`，由 Session 循环消费 | Source 并发写入，Session 调度普通、优先和即时消息。可通过 Session 修改或撤回待处理项。 |
| 模型响应缓冲 | `Queue[ModelResult]`，由 Session 循环消费 | 模型任务提交归一化响应或错误，携带 TurnID、ModelCallID 和尝试 ID。Session 校验归属后推进状态。需要缓冲多个异步结果时可启用。 |
| Dispatch 前 | `Queue[Notification]`，由 Dispatch 的投递任务消费 | 按 FIFO 投递已提交事件和需要展示的流式增量。 |
| Dispatch 后 | 例如每个 SSE 订阅各有一个 `Queue[Notification]`，由对应连接消费 | 支持异步扇出和每个订阅的独立容量。慢订阅按自身游标补读已提交事件。 |

这些队列可以各自设置容量与关闭时机。模型结果随 Turn 和调用 ID 流向 Session，Session 提交后产生的通知再进入 Dispatch 队列。输出缓冲使用 FIFO 保持提交顺序，订阅消费速度由各自的缓冲与重连策略处理。

### inputQueue 的调度和控制

| 操作 | 草案语义 |
| --- | --- |
| 普通排队 `Normal` | 默认从普通队列尾部入队，同级 FIFO。空闲时 Session 按队列顺序开始下一轮。 |
| 优先插入 `Next` | 排在普通消息前面，插入的消息之间按入队顺序处理。当前 Turn 继续执行。 |
| 即时输入 `Immediate` | 唤醒 Session 循环，使其可以打断活动 Turn。就绪消息优先于 `Next` 和 `Normal`，具体打断规则见第 7 节。 |
| 批量写入与取出 | 批量写入在一个队列操作中接收整批，同优先级保留批内顺序。Session 可逐条处理，也可成批读取就绪候选。需要保留改单和撤回能力时，每次只正式取走即将执行的那条。 |
| 修改或取消 | 由队列按消息 ID 处理。修改保留 ID、优先级和排队位置，取消移除该条。已被 Session 取走的消息返回 `ErrMessageNotPending`，活动 Turn 通过 `CancelTurn` 控制。 |

队列有界，写入可等待容量，直到 context 结束或入口关闭。单批超过队列总容量时直接返回错误。批量读取当前可用记录即可，等待新消息使用队列通知。Session 读取一批候选时保留其排队状态，开始某条之前重新检查队列和最新优先级。修改、取消和正式取出经过同一同步边界。修改先成功则使用新内容，取消先成功则跳过该条。批量读取属于调度，默认仍是一条消息开启一个 Turn。

Source 实现是否可以执行取消或修改，取决于宿主给它的能力。`Source.Run` 的最小权限是 `InputWriter`。如果 HTTP client 需要同时处理新消息、编辑和撤回，宿主可以给这个 client 额外注入 `PendingInputEditor`，由 Session 提供对应方法。CLI 或其他直接调用 SDK 的宿主也可以使用同一组控制方法。

例如 A 正在执行，B 已经普通入队。Source 把 C 以 `Next` 入队后，Session 会在 A 结束时先取 C。此时在队列里把 C 改为 C′，下一轮使用 C′。撤回 C 后，Session 继续取 B。

队列里的消息暂存在进程内。循环提交 `TurnStarted` 时保存消息 ID，之后通过独立任务异步调用可选的 `Ack`。Ack 表示接收已提交，存储持久性取决于配置的 Store。需要跨重启重投去重的适配器提供稳定 ID 并使用持久 Store。重投同一 ID 时，已提交的消息重新确认，排队中的重复消息随原消息一起确认。确认失败保留已提交的 Turn，适配器可以重试确认或等待重投。正常结束时等已安排的确认完成，确认任务遵守 `ctx` 取消和适配器配置的超时。一次性消息省略 ID 时由 Core 分配。

替换作用于本次内存队列，开始 Turn 时记录采用后的消息。配置会话持久化时，`CancelPending` 先提交该 ID 的取消记录，再移出队列并确认，重投时复用该记录。提交期间该条由循环保留，提交失败时按会话存储错误处理。队列里发生的修改和取消在 Turn 开始前对模型不可见。

同一 Session 同时只有一次 `Run`。`Source.Run` 返回后，Session 关闭写入并处理完已入队的消息。返回非空错误时，排空后把包装过的 Source 错误交给调用方。等待中的外部审批或工具结果仍可送达，直到结果、期限或运行 context 取消。控制入口未运行时返回 `ErrSessionNotRunning`。常规模型业务失败只结束本轮。存储失败、活动写入冲突或 `Run` context 取消会停止运行并取消 Source。在需要恢复持久会话的入口中，可以重新打开 Session 并注入对应的 Source。

## 3. Model 和 Client 怎么从 Agent 传下去

下面是 `agent/model` 中的契约草案。现有 `Request` 的 `Prompt`、`Messages`、`Tools` 和 `GenerateFunc` 可以继续沿用。

```go
type Client interface {
    Generate(context.Context, Request) (Response, error)
}

type Binding struct {
    Model   Info
    Client  Client
    Counter Counter
}

type Info struct {
    ID                  string
    Revision            string
    ContextWindow       int64
    MaxInputTokens      int64
    DefaultOutputTokens int64
    SupportsTools       bool
    SupportsStreaming   bool
}

type Counter interface {
    Count(context.Context, Request) (Measurement, error)
}
```

1. `Agent` 提供按逻辑 ID 选默认版本、按 ID 与版本匹配历史绑定两种查找。现有 `model.GenerateFunc` 加一个 `Generate` 方法即可接入。HTTP 适配器持有 endpoint、认证、厂商模型名和可复用传输，负责将公共请求转换为线上格式。
2. `NewSession` 优先使用 `WithSessionModel`，否则采用 Agent 默认绑定，把选中的逻辑模型 ID 和版本保存到会话头。`OpenSession` 用保存的身份匹配 Agent 当前提供的绑定，也要解析活动 Turn 当时选中的绑定。版本无法解析时返回 `ErrModelBindingUnavailable`，以便宿主显式选择迁移或补回配置。
3. 创建 Turn 时优先使用 `InputMessage.ModelID`，然后使用已固定的 Session 绑定，并固定到 Turn 结束。历史记录模型身份、生成参数、结束原因、实际模型与 Usage。模型 Client 实例、传输和认证在进程内由 Agent 复用。
4. 每次模型调用由 `Context` 读取当前 Binding 的 `Info` 和 `Counter`，将选择的 `ModelID`、`MaxOutputTokens` 随消息和工具定义放入 `model.Request`。Session 把同一个请求交给同一个 Binding 的 `Client.Generate`。`Turn` 可以读取这一已解析的绑定，建请求、发请求和计量使用同一次解析的结果。
5. `WithCompactionMode` 只选择运行方式。Agent 构造 Session 时由 SDK 配好 Context 的压缩策略和依赖。本地模式默认根据 Turn 绑定复用主模型的 Client 执行独立摘要请求，也可以在 SDK 扩展层配置专用模型。原生模式使用主模型 Client 的原生压缩能力。显式请求的能力缺失时返回 `ErrUnsupportedCapability`。

`model.Response` 在现有 `Message` 和 `FinishReason` 基础上增补 `ActualModel` 和可选 `Usage`。`Usage` 记录输入、输出和可用的缓存计量，缺失值保留未知状态。计量属于模型调用记录。`Message` 保留 `Role`、`Text`、`Calls`、`ReplyTo` 等对话字段。 [现有模型契约](../model/model.go) · [现有消息契约](../message/message.go)

### Prompt 接口与 Agent 注入

Agent 持有 `Prompt` 接口。SDK 提供静态实现，应用也可注入读取项目规则、使用模板或组合多段指令的动态实现。构造阶段通过 `WithPrompt` 显式确定本 Agent 的系统提示词提供者，缺失或传入空接口返回 `ErrConfig`。静态实现接收空字符串时表示应用显式选择空系统指令。

```go
type Prompt interface {
    Build(ctx context.Context, input PromptContext) (SystemPrompt, error)
}

type PromptContext struct {
    SessionID   string
    TurnID      string
    Model       model.Info
    Workspace   WorkspaceSnapshot
}

type SystemPrompt struct {
    Content string
    Version string
}

type StaticPrompt string

func (p StaticPrompt) Build(ctx context.Context, _ PromptContext) (SystemPrompt, error) {
    if err := ctx.Err(); err != nil {
        return SystemPrompt{}, err
    }
    return SystemPrompt{Content: string(p)}, nil
}

func WithPrompt(prompt Prompt) Option
```

`PromptContext` 是本轮已解析配置的只读快照，切片和可变内容传入独立副本。Agent 共享 Prompt 实现，实现应支持并发调用和 context 取消。`Version` 标识模板或外部规则版本，SDK 同时计算实际 Content 的摘要，作为请求缓存和恢复核对的依据。动态实现可在自身构造时接收应用的资料服务、配置或 label 渲染器。

```go
func newConfiguredAgent(binding model.Binding) (*core.Agent, error) {
    return core.New(binding,
        core.WithPrompt(core.StaticPrompt("你是项目开发助手。执行任务前确认相关代码和约束。")),
        core.WithCompactionMode(core.CompactionLocalAsync),
    )
}
```

### 提示词从构建到模型调用

1. SDK 入口按自身契约处理会话，新输入经队列进入执行时解析本轮模型和环境绑定。创建 Turn 记录，进入 `Preparing`。
2. Session 启动可取消的提示词准备任务。任务使用本轮配置调用 `Prompt.Build`，返回 `SystemPrompt` 和执行归属。
3. Session 核对当前 Turn 和执行代次，保存提示词正文、内容摘要和版本。成功提交后，Context 安装该轮的系统提示词快照，使旧请求计量缓存失效并递增视图版本。单次临时执行在内存提交边界应用同样的变化。
4. 每次模型请求准备时，SDK 根据当前 Agent 配置、Sandbox 能力和策略解析工具。Context 渲染本次需要的 label 片段，把提示词快照写入 `model.Request.Prompt`，历史和本轮消息写入 `Messages`，本次工具声明写入 `Tools`，再计量完整请求并按模式处理压缩。
5. 本轮工具循环的后续模型请求复用提示词快照。下一轮重新调用 Build，新结果替换 Context 当前的 system 槽位。每轮的提示词版本和正文留在历史记录中。

```text
Source → inputQueue → 开始 Turn 并解析模型/环境
    → Prompt.Build(本轮配置快照)
    → 保存 SystemPrompt 快照
    → 本次请求解析工具 → Context 渲染 label、计量及必要的压缩
    → BuildRequest → 模型 Client
    → 工具结果进入 Context → 重新解析工具、复用本轮提示词继续生成
```

Prompt 需要读取文件或远端资料时，读取发生在该实现的 Build 中。是否读取会话历史仍由 SDK 入口定义，单次对话也能使用相同的 Prompt。队列内尚未执行的消息不会触发构建。构建失败时记录本轮准备失败，通过事件暴露错误，后续输入按循环规则继续。构建期间被取消时，迟到的结果无法安装到后续 Turn。

### 提示词与 Context 压缩、恢复

| 场景 | SDK 内部行为 |
| --- | --- |
| 本地同步压缩 | 当前 system 快照作为固定输入参与完整请求计量，摘要覆盖范围排除它。Context.Apply 替换历史后继续使用同一份 system 快照。 |
| 本地异步压缩 | 压缩候选只绑定其历史覆盖范围。应用到新 Turn 时，用新 Turn 当前的 system、工具和模型重新计量。模型或覆盖范围不兼容时按候选失效处理。 |
| 原生压缩或续接 | 模型适配器按协议发送、继承或更新 system 指令。system 内容摘要变化时先检查续接状态能否接受更新，必要时从可重放状态重建并重新检查预算。 |
| 活动 Turn 恢复 | 使用该轮已提交的 SystemPrompt 快照，接续时沿用其规则和版本。只有提示词结果尚未提交的准备步骤才需要重新调用 Build。 |
| 新一轮开始 | 调用 Build 获得新的快照，使 Context 的 system 槽位和请求计量缓存一起更新。 |

Prompt 可以复用 label 系统组织提示词片段。`tool_output_offloaded`、`context_summary` 等包含运行资料的 label 根据所属消息角色进入 Context。SDK 保留它们的来源及引用关系。模型原生压缩产物继续由协议适配器保管。

`PromptContext` 保留本轮环境信息，工具定义由每次请求的运行时解析结果提供。SDK 随工具变化更新 `Request.Tools`、相关读取说明和请求计量。需要生成工具使用指引时，在本次请求准备阶段根据同一工具快照渲染 label 片段，保留它的来源和版本。

## 4. 运行时 Context 与压缩

### 首次加载由 SDK 入口定义

| 公开入口的语义 | 首次是否读取会话历史 | 交给 Core 的起始状态 |
| --- | --- | --- |
| 独立的单次对话 | 该入口可定义为直接处理本次输入，跳过会话历史读取。 | 本次执行的临时状态，由 Agent 的请求配置和调用方本次提供的内容组成。运行时 Context 保留这次执行中新增的工具往返。 |
| 显式新建空会话 | 从空历史创建会话记录。 | 已创建的会话头、已选的模型与环境绑定，以及空的历史和摘要。 |
| 指定 Session ID 进行对话 | 入口判断当前是否已有可复用的会话状态。已打开的 Session 可以直接沿用运行视图，需要恢复时按 ID 调用 `Store.Load`。 | 已解析的会话状态，包含历史、已生效摘要和未完成调用。按第 9 节恢复未完成操作。 |
| 接收已经打开的 Session | 直接接续该 Session 的当前状态。 | 该对象持有的运行时 Context 和最新提交版本。 |

指定的 Session ID 缺失时，要求已有会话的入口返回会话不存在错误，声明了打开或创建语义的入口才会创建。存储读取出错时把错误交给调用方，后续执行以该入口完成会话解析为前提。`Session.Run` 从已准备的状态启动循环和 Source。Context 从该状态构造，Source 将运行消息写入队列。

入口还可以显式接收随调用传入的消息、项目资料或已有快照，并按接口契约纳入起始 Context。构造不含历史的 Context 仍可使用 Agent 的系统指令、本次消息和工具定义。动态资料或已保存的资料引用按对应入口的约定解析和更新，恢复时沿用历史中已有的版本。

Session 循环独占运行时 `Context` 的写入。`Context` 和 `Turn` 共用提交顺序。会话入口使用 Store 保存原始历史和生效的压缩记录，Store 提交成功后，循环在同一步更新内存，再发布通知并启动后续工作。单次对话可在本次执行的内存状态中应用同一批变更。可恢复的 Session 在提交后、更新内存前退出时，从 Store 重建同一视图。

### 运行时数据和增量更新

| Context 持有的数据 | 更新时机与含义 |
| --- | --- |
| 系统指令和资料引用 | system 槽位采用当前 Turn 已提交的 Prompt 快照，每轮按上节流程构建。资料按入口及应用配置纳入，保留来源、角色和版本。 |
| 已生效的压缩状态 | 本地模式保存摘要、被覆盖的消息组及前一摘要 ID。原生模式保存适配器专用续接状态及其覆盖位置。恢复时采用已提交的压缩状态。 |
| 近期历史 | 用有序 Turn 或消息引用保存压缩范围之外的历史，并按策略保留最近若干组原文。 |
| 活动 Turn | 保留本轮用户消息、已完成工具批次与待配对批次。待配对部分用于接收工具结果和恢复调用。 |
| `ContextVersion` | 任何会改变后续模型可见内容的变更都会递增。审批等待、投递完成、用量等纯状态更新使用 Store revision。 |
| 请求计量缓存 | 键包含运行视图版本、模型及适配器版本、系统指令和工具等影响计量的请求配置、续接状态及新增消息。压缩生效后使当前计量缓存失效，下一请求按新视图计量。已发出的请求保留当时测量值。 |

- `TurnStarted` 把本次用户输入纳入活动视图。排队、修改尚未取出的输入和取消排队输入只影响队列。
- 模型返回工具调用时，提交助手调用消息与整批 pending 记录，并追踪每个调用 ID。工具结果逐条持久化。收齐该批所有结果时，按模型声明的顺序把调用消息和结果整组加入模型视图。审批拒绝这种可供模型处理的终态也生成配对结果。
- Turn 结束后，把用户输入、完整工具批次和最终助手消息转入近期历史。中断或失败的 Turn 保留可用的完整前缀，可按策略附简短状态。未配对的助手工具调用和同批部分结果仍在原始历史中，模型投影排除整批。
- 运行时视图可以保留消息引用并按需取正文。`Context` 持有 `Compactor`。循环在启动生成或压缩任务前冻结视图，工作任务使用快照。压缩结果通过 `Context.Apply(update)` 生效，常规模型和工具提交沿同一循环更新视图。

### SDK 内部的窗口计算

每轮初次生成和每批工具结束后的生成都进入 `Preparing`。冻结视图按可用的系统指令、资料、带来源的历史摘要、近期历史、本轮用户消息和完整工具批次组装。工具索引和生成参数随本次请求一并固定。工作任务完成预算检查后回传请求，以及 `TurnID`、本次 `PreparationID`、`ContextVersion`。主循环确认三者仍匹配才提交 `ModelCallStarted`，记录请求摘要、预算和来源引用，再把该请求交给绑定的 Client。请求映射中的工具 schema、媒体、引用预览和协议开销由该模型的 Counter 共同计量。

Context 在每次发送前执行下面的计算。预算使用当前 Turn 的模型能力，输出预留写入实际请求。

```text
outputReserve  = 本次实际请求的输出上限
hardInput      = min(已知模型输入上限, 已知共享窗口 - outputReserve,
                     已配置应用输入上限) - safetyMargin
effectiveInput = 绑定的 Counter 对最终模型输入的计量
remainingInput = max(0, hardInput - effectiveInput)
```

`min` 只取已知且适用的限制，零或负的剩余预算按相应限制判断。`effectiveInput` 覆盖模型实际看到的历史、系统指令、工具 schema、媒体及协议开销。原生续接模式还要算续接状态代表的上下文。传输请求只带新增消息时，新增消息的 token 只能作为增量。计量采用适配器能够提供的完整请求计数、可验证基准加增量的估算，或者 `Unknown`。原生模式可以由服务端负责窗口限制，同时保留 `Unknown` 供 SDK 展示。输入占用或限制未知时，输入余量也标记为未知。若应用启用严格预算并要求发送前计量，缺少有效结果时返回 `ErrBudgetUnknown`。应用的硬上限与厂商协议的请求大小限制同时生效。

本地模式的软阈值和压缩目标由 SDK 内部根据有效硬预算派生。比如硬上限为 24k，策略可取 20k 触发、17k 作为压缩目标。目标值用于规划，最终是否可以发送由完整请求的重算结果决定。每个压缩任务依自身模型绑定独立计算输入、输出限制。摘要请求用量与主模型生成用量分别记录。

每次主模型调用保存自己冻结的请求计量和实际 `Usage`。流式输出来后，只能先记该次调用的暂时进度。完整结果提交后，成为下一次请求输入的一部分时再由 Context 计量。已取消或过期的响应按执行事实记录能够确认的 Usage，未进入会话历史的内容不进入下一次请求。无法确认的用量保留未知。

提供商续接状态绑定实际模型 Client、模型版本和已处理的历史位置。适配器按具体协议选择续接状态加新增消息、重放压缩产物，或重新发送完整视图。本地压缩使旧续接状态与新视图不匹配时，适配器从新的视图重新开始。原生压缩之后按服务端返回的状态续接。

### Compactor 接口与默认实现

```go
type Compactor interface {
    Compact(ctx context.Context, input CompactionInput) (CompactionResult, error)
}

type CompactionInput struct {
    PreviousSummary string
    Messages        []message.Message
}

type CompactionResult struct {
    Summary string
    ModelID string
    Usage   *model.Usage
}
```

`Compactor` 是本地模式使用的实现接口。常规入口由 SDK 配置内置实现，使用模型绑定执行摘要请求，具备扩展需求的集成层可以替换实现。`Context` 在内部管理阈值、保留范围、尝试次数和期限。

`Session` 持有 `Context`，`Context` 持有并调用 `Compactor`。`PreviousSummary` 是相同范围已有或本次分段产生的摘要，`Messages` 是 Context 预先选定的历史。实现应支持并发调用和 context 取消，并返回覆盖本次全部输入的摘要候选。Context 负责选择范围和重建请求，Session 负责调度任务、校验归属和提交结果。

### Context 刷新协议

下面是 SDK 内部协作契约。调用方通过 `WithCompactionMode` 选模式，循环完成全部步骤。这里区分压缩任务返回的候选和已经可以提交的 Context 更新，以便异步压缩期间接收新消息。

```go
type Context struct {
    compactor Compactor
    state     contextState
}

type contextState struct {
    Version      uint64
    Generation   uint64
    SummaryID    string
    Entries      []contextEntry
    Continuation *model.ContinuationState
}

type compactionPlan struct {
    ID            string
    Generation    uint64
    BaseSummaryID string
    Covered       []groupRef
    Input         CompactionInput
}

type compactionCandidate struct {
    Plan   compactionPlan
    Result CompactionResult
}

type contextUpdate struct {
    ID              string
    ExpectedVersion uint64
    Next            contextState
    Prepared        preparedRequest
    Record          compactionRecord
}

func (c *Context) PlanCompaction() (compactionPlan, bool)
func (c *Context) Compact(ctx context.Context, plan compactionPlan) (compactionCandidate, error)
func (c *Context) PrepareUpdate(ctx context.Context, view contextSnapshot,
    candidate compactionCandidate, binding model.Binding) (contextUpdate, error)
func (c *Context) PrepareNativeUpdate(ctx context.Context, view contextSnapshot,
    call modelCallSnapshot, response model.Response) (contextUpdate, error)
func (c *Context) Apply(update contextUpdate)
func (c *Context) BuildRequest(ctx context.Context, binding model.Binding) (preparedRequest, error)
```

这些方法的导出形式用于说明职责，落地时可收为 Core 私有方法。`Generation` 在模型绑定、压缩模式或会话执行代次切换时变化。`groupRef` 包含消息组 ID、内容版本和摘要。`contextEntry` 表示原始消息组、摘要或原生压缩产物的有序引用。`preparedRequest` 保存完整请求、请求配置的摘要和窗口计量，并绑定 Context 版本及模型绑定。

**Context 调用压缩器。** 循环调用 `PlanCompaction`，在本轮提交压缩开始记录后，把计划交给执行任务。任务调用 `Context.Compact(ctx, plan)`，该方法用 `plan.Input` 调自己持有的 `Compactor.Compact`，返回候选。任务只访问不可变计划和固定的压缩器依赖。计划生成时复制消息正文、参数及其可变成员，Context 可以继续接收新提交的消息。

**Context 生成待提交更新。** 候选回来后，循环取得最新快照，交给 `PrepareUpdate`。该方法完成下面的工作。

1. 检查执行代次、基准摘要和覆盖消息组的 ID、版本仍然匹配。新追加的后缀允许保留，被覆盖范围变化则返回 `ErrCompactionStale`。
2. 复制最新运行视图的引用集合，在各个覆盖位置插入摘要，移出对应的原始消息引用。仍被保留的系统指令、用户请求和工具批次沿用原顺序。构造 `Next`，版本设为当前版本加一。
3. 如果本地摘要使续接状态失去对应的原始输入，清空 `Next.Continuation`，由模型适配器从新视图组装请求。原生结果由 `PrepareNativeUpdate` 安装新续接状态和可重放产物。
4. 按同一份请求配置分别组装旧视图和 `Next` 的完整输入，得到 `before` 和 `after`。本地摘要候选需更小且满足输入硬预算。原生候选使用适配器能确认的有效计量，未知时沿用原生模式的未知预算规则。
5. 把已验证的新请求、计量、覆盖记录和完整 `Next` 放入 `contextUpdate`。此时当前 Context 仍使用旧状态。

**提交后刷新。** `PrepareUpdate` 可能调用远程计量器，因此在工作任务中执行。结果回到循环时再次核对 `ExpectedVersion`、模型绑定和请求配置。如果已有新提交改变视图，使用当前快照重新执行准备。核对通过后，同一循环顺序执行 `Store.Commit` 和 `Context.Apply`，期间暂停处理会改变会话或 Context 的其他命令。Source 可以继续把消息放入独立输入队列。

`Apply` 直接把 `state` 切换到预先验证的 `Next`，用新版本替换旧窗口计量缓存。新请求的 `effectiveInput` 和 `remainingInput` 跟随该缓存更新。未知计量保持未知。切换完成后释放 Context 对覆盖正文和旧缓存的引用，原始持久历史可按需读取。在途模型请求及其冻结快照独立保留到请求结束。所有数据构造和条件校验在提交前完成，`Apply` 只执行内存替换。

提交失败时，SDK 保留旧 Context，按 OperationID 核对存储结果，确认前停止推进。提交成功后进程退出时，恢复入口读取压缩记录重建 `Next`。提交与 Apply 完成之后再发布 `CompactionApplied`。下一次 `BuildRequest` 只读取当前生效的状态，已有的准备结果只有版本、绑定和配置都匹配才可复用。

```mermaid
sequenceDiagram
    participant S as Session 循环
    participant C as Context
    participant W as SDK 工作任务
    participant P as Compactor
    participant D as Store
    participant L as 模型 Client
    S->>C: PlanCompaction()
    C-->>S: 冻结计划
    S->>D: 提交压缩开始
    S->>W: 启动 Context.Compact(plan)
    W->>P: Compact(plan.Input)
    P-->>W: 摘要结果
    W-->>S: compactionCandidate
    S->>W: Context.PrepareUpdate(最新快照, 候选)
    W-->>S: contextUpdate
    S->>S: 核对视图版本和请求配置
    S->>D: 提交覆盖范围、摘要及计量
    D-->>S: 提交成功
    S->>C: Apply(update)
    S->>C: BuildRequest()
    C-->>S: 新视图的请求和计量
    S->>D: 提交模型调用开始
    S->>L: Generate(新请求)
```

#### 同步压缩的刷新示例

```text
当前视图 v10 = [系统指令, M1, M2, M3, M4, M5]
计划覆盖     = [M1, M2, M3]
Compact 返回 = S
PrepareUpdate(v10, S)
候选视图 v11 = [系统指令, S, M4, M5]
完整请求计量 = 22k → 14k，硬输入上限 24k
Commit 成功 → Apply(v11)
当前视图     = [系统指令, S, M4, M5]
输入余量     = 10k
BuildRequest 采用 v11
```

等待期间 Turn 显示 `Compacting`。循环继续处理取消和即时输入，压缩任务遵守取消。每条候选都关联执行代次，取消后使候选失效。待发的主模型请求等这条路径完成，软阈值失败时才可以使用仍然合规的旧视图。

#### 异步压缩的刷新示例

```text
启动任务时 v10 = [系统指令, M1, M2, M3, M4, M5]
冻结覆盖       = [M1, M2, M3]
主模型和工具提交 M6、M7
当前视图 v12   = [系统指令, M1, M2, M3, M4, M5, M6, M7]
Compact 返回   = S
PrepareUpdate(v12, S) 验证覆盖范围并保留 M4～M7
候选视图 v13   = [系统指令, S, M4, M5, M6, M7]
完整请求计量   = 26k → 17k，硬输入上限 24k
Commit 成功 → Apply(v13)
下一请求使用 v13，输入余量 7k
```

若准备 v13 期间又提交了 M8，版本核对失败。SDK 基于包含 M8 的最新视图重新组装和计量后再提交。已经生成的摘要 S 可复用，前提是它的覆盖组和基准摘要仍匹配。在途调用 A 保留发送时的快照和计量，新的 Context 供后续请求使用。后台压缩本身独立记录状态，A 仍可处于 `Generating`。

#### 原生压缩的刷新示例

```text
本地当前视图 = [系统指令, M1, M2, M3, M4]
Client 返回原生产物 P 或续接状态 K
适配器确认 P 已替代 M1～M3
PrepareNativeUpdate 生成 [系统指令, P, M4] 或 [系统指令, K, 未消费消息]
提交原生状态、覆盖关系及同次助手输出
Apply 更新本地视图，释放 M1～M3 的热内存引用，失效旧计量
BuildRequest 按适配器协议重放 P 或使用 K 续接
```

若同次返回的工具调用已包含在 K 中，调用归属和参数留在活动执行记录里，后续只追加尚未消费的结果。只收到压缩发生标志时，SDK 保留现有正文及未知的压缩状态，等待适配器确认可替代的范围。具体原生产物和窗口计量规则见下文。

### 三种压缩执行范本

```go
type CompactionMode uint8

const (
    CompactionDisabled CompactionMode = iota
    CompactionProvider
    CompactionLocalSync
    CompactionLocalAsync
)

func WithCompactionMode(mode CompactionMode) Option
```

常规调用方在现有的模型配置之外只传压缩模式。范本由 Agent 为新 Session 提供选定的模式，持久会话保存模式，恢复时重新解析对应能力。`CompactionDisabled` 执行常规预算检查。具体阈值、摘要器、计量器和保留规则由 SDK 和模型适配器装配。三种模式共用 Context 的重建与清理路径，Session 在成功提交后调用 `Context.Apply`。

```go
func newAgent(binding model.Binding, prompt core.Prompt, mode core.CompactionMode) (*core.Agent, error) {
    return core.New(binding, core.WithPrompt(prompt), core.WithCompactionMode(mode))
}
```

| 模式 | 谁执行压缩 | 一次主模型请求何时可以发送 | 生效结果 |
| --- | --- | --- | --- |
| `CompactionProvider` | 模型 Client 适配生成过程中触发的原生压缩，或调用厂商的显式压缩端点 | 生成过程内压缩遵循厂商的请求接收规则。显式端点在需要压缩时先返回供下一次请求使用的状态 | 适配器返回的续接状态或压缩产物，以及可用的 Usage |
| `CompactionLocalSync` | Context 调用注入的 `Compactor` | 请求触发压缩后，等待候选验证和提交。软阈值压缩失败时可以发送仍在预算内的原请求 | 对既定历史范围生效的本地摘要 |
| `CompactionLocalAsync` | Context 在后台对已提交的历史快照调用同一个 `Compactor` | 旧视图仍满足预算时可以发送。下一次请求超限时等待可用的压缩结果，必要时触发当前请求的同步压缩 | 验证范围并合并最新未覆盖消息后的本地摘要 |

#### LLM 服务端原生压缩

模型 Binding 声明原生压缩能力。生成过程中触发的能力由模型 Client 映射 `Request` 的原生压缩选项，并从普通或流式 `Response` 归一化压缩结果。提供显式端点的 Client 可以额外实现 `CompactContext(ctx, request)`，返回厂商压缩产物、续接状态与该次调用用量。适配器自身判断请求是否符合该端点限制。SDK 从固定的调用前快照冻结该请求，在适配器支持的范围内传入所需的配置和状态。

```go
// agent/model 中的可选能力和结果类型。
type ContextCompactingClient interface {
    CompactContext(ctx context.Context, request Request) (NativeCompaction, error)
}

type NativeCompaction struct {
    State          ContinuationState
    CoveredGroups  []string
    ConsumedGroups []string
    Usage          *Usage
    Pause          bool
}
```

生成请求可携带原生压缩配置和可用的续接状态。生成响应可同时带最终业务结果和原生压缩记录。`Pause` 对应压缩完成后需要续接的响应，显式压缩端点直接返回新状态。`ContinuationState` 由适配器定义可持久化的数据表示。服务端只有在接受请求后才可能执行请求内压缩。发送前仍要满足该协议的请求接收条件，服务端拒收且无可用续接状态或显式端点时，报告上下文超限。

生成过程中出现压缩记录时，适配器把厂商返回的压缩内容与对用户可见的助手输出分别交给 Core。若厂商暂停生成并要求客户端续接，适配器将结果归一化为可恢复的压缩边界，Session 提交后，在同一 Turn 内重新进入 `Preparing`。适配器从该边界续接，直到生成最终回复或工具调用。若厂商在同一请求内继续生成，则在该次响应提交时一并保存压缩状态。显式端点在下一次生成前走 `CompactionStarted` 到 `CompactionApplied` 的提交路径。

**本地 Context 如何收口。** 请求发出前，Context 记录本次可被适配器引用的有序消息组及模型绑定。响应返回时，适配器将其映射为 `CoveredGroups` 和 `ConsumedGroups`。前者是由压缩产物替代的完整消息组，后者是新的服务端续接状态已包含的组，可能还包含原样保留的用户消息或同一响应生成的助手调用。客户端需要重放厂商产物时，`State` 也保存其中需要原样发送的条目。适配器可以只报告已确认的范围。

1. Session 核对响应绑定到当前模型调用，并验证适配器报告的范围属于请求快照或本次一起提交的输出。先原子保存续接状态、覆盖关系、合法助手输出和用量，Context 再应用这批变更。
2. Context 将已被替代的原始内容从模型请求视图移出，释放其中在热内存中已无引用的正文和旧计量缓存。仍参与未完成工具调用、审批或结果配对的记录保留在运行状态中。未确认已覆盖的消息继续留在本地视图。Store 中的原始历史仍可用于回放和按需重建。只收到压缩标记或 Usage 时保留现有视图，等适配器提供可用产物或确认覆盖范围。
3. 下一次请求按协议重放压缩产物和需原样发送的内容，或者使用续接 ID 加尚未被该状态消费的消息。继续保留可见的系统指令、工具 schema 和最新用户输入，交由适配器决定各项由服务端继承还是本次显式发送。对于已消费但仍等待结果的工具调用，保留调用 ID 供结果配对，适配器只追加服务端尚未收到的结果。续接失效时按配置从已提交的可重放产物或原始历史重建，再检查新请求预算。

**窗口怎么恢复。** 计量键从旧续接状态切换到新状态。可重放的产物按适配器实际构建的完整输入重新计量。只有远端续接 ID 时，优先使用提供商的有效窗口计量。若适配器能验证某个压缩后基准对应的覆盖位置，可用该基准加尚未包含的输入增量估算。无法确认基准或计量方式时标记 `Unknown`。例如新状态已经包含 A 的工具调用，B 的增量只计新工具结果和该协议新增的请求内容。压缩调用的 Usage 单独落账。

原生状态至少关联模型 Client 的逻辑绑定和版本、生成请求 ID、已处理消息位置、适配器版本以及续接所需的 ID 或不透明压缩内容。适配器负责将产物放入后续请求，并处理状态已失效时的重新同步。若厂商端会话在取消后可能已经前移，适配器先校验或重建续接状态再提交下一请求。OpenAI Responses 的 `/responses/compact` 返回可用于后续请求的压缩产物。Anthropic 的生成过程可以返回 compaction block 并暂停，要求客户端带回原始块。 [OpenAI SDK](C:/Users/xiao6/go/pkg/mod/github.com/openai/openai-go/v3@v3.95.0/responses/response.go:163) · [Anthropic SDK](C:/Users/xiao6/go/pkg/mod/github.com/anthropics/anthropic-sdk-go@v1.81.0/betatoolrunner.go:725)

#### SDK 本地同步和异步压缩

两条路径共用 Context 的规划和验证。Context 以已提交的消息组为边界，选取可压缩的旧历史。保留系统指令、固定资料、当前用户请求、未完成工具批次和近期历史。长工具循环中可压缩当前 Turn 较早的完整工具批次。选区跨过必须保留的消息时，为每个连续分段分别记录覆盖消息组和摘要位置，按原位置应用。

```go
// Session 生成任务及压缩任务都从 Context 提供的快照开始。
func (c *Context) Compact(ctx context.Context, plan compactionPlan) (compactionCandidate, error)
func (c *Context) PrepareUpdate(ctx context.Context, view contextSnapshot,
    candidate compactionCandidate, binding model.Binding) (contextUpdate, error)
```

`Compact` 在工作任务里只读取计划及固定的 Compactor 配置。`PrepareUpdate` 用最新快照评估候选并返回拟提交变更。Session 在提交前核对这次验证所依据的版本，提交完成后调用 `Context.Apply` 更新运行时视图。

Session 提交 `CompactionStarted` 后运行由 Context 构造的任务。Context 把选中的数据快照交给 `Compactor.Compact`。内置模型实现使用摘要模型自己的窗口和输出额度，发送空工具列表，并将摘要模型未正常结束作为错误返回。实现返回 `ErrCompactionInputLimit` 时，Context 可以缩小选区或在策略上限内分段计算。任务返回候选摘要、基准摘要 ID、覆盖消息组的有序 ID 和内容摘要，以及本次压缩用量。任务在快照上运行。

同步模式的「同步」是指本次生成等待压缩结果。Session 仍用可取消的任务执行，等待期间继续处理输入和取消。异步模式达到软阈值时，每个 Session 可启动一个后台任务，并在旧视图合规时继续生成。后台任务可以跨 Turn 完成。运行中的主模型请求使用发送时冻结的请求和续接状态。候选返回时，Session 在下一次模型请求冻结前尝试提交它。

提交前核对基准摘要、覆盖消息组、模型或策略代次。若只追加了新消息，就在最新视图里用摘要替换覆盖部分，并保留未覆盖内容。已覆盖内容发生变动、被其他摘要替代或本次执行失效时，丢弃候选。Context 以最新完整请求为基准比较压缩前后 token。如果计量期间有提交改变模型可见内容，重新基于最新视图计量再提交。Session 用一次提交记录摘要、覆盖范围和新视图。后续调用根据新视图重新计量输入。

| Context 内部步骤 | 本地同步 | 本地异步 |
| --- | --- | --- |
| 冻结输入 | 冻结正在准备发送的完整视图和可压缩组。 | 冻结可压缩组及其原始版本，允许后续助手输出和工具结果在同一 Session 提交。 |
| 算压缩前占用 | `before = Count(Build(冻结视图))`，覆盖系统指令、工具定义和本轮消息。 | 发送 A 时单独记录 A 的计量。候选返回后，用**最新视图**计算 `before = Count(Build(最新视图))`，包括期间已提交的后缀。 |
| 算压缩后占用 | `after = Count(Build(冻结视图替换覆盖组后的结果))`。 | `after = Count(Build(最新视图替换同一覆盖组后的结果))`，保留同一份最新后缀。两个计数使用相同模型、工具和输出预留。 |
| 应用与清理 | 提交后移出已覆盖组的正文、更新摘要索引并失效旧计量缓存。当前待发请求使用新视图。 | 同步执行相同清理。已经发出的请求各自保留快照直至结束。下一次请求冻结时采用最新已提交摘要和后缀。 |

本地模式要求 `after < before` 且 `after <= hardInput`。Context 计算新输入余量为 `hardInput - after`。候选挑选可以用消息组的估算值加速，提交和发送边界以完整请求计量为准。会话累计 Usage 与窗口占用是独立的值。

软阈值触发失败时，仍符合硬预算的请求可以继续。到发送边界已经超限时，等已有任务完成并验证结果，或同步选区压缩。达到期限、次数上限或无可压缩内容时返回 `ErrContextLimit`。重启采用最后一次 `CompactionApplied`。只有开始记录的本地任务标记为中断，后续按预算重新判断是否触发。

#### 同一个 A → B 请求范例

假设预留输出后，主模型输入硬上限为 24k，软阈值为 20k。A 的原始输入计量是 21k，生成的工具调用占用 1k。工具结果追加后，按原视图构建的 B 是 26k。

| 模式 | A 到 B 的过程 |
| --- | --- |
| 原生 | A 的响应给出可续接状态。假设适配器确认压缩后的窗口基准为 13k，已包含 A 的工具调用。若 B 新增的有效输入经该协议估算是 4k，则 B 的窗口估算为 17k，输入余量 7k。B 的增量请求只发送状态尚未消费的消息。 |
| 本地同步 | A 准备阶段测得 21k，达到 20k 后先压缩。假设候选完整计量为 15k，提交后从该视图发 A，输入余量 9k。追加工具调用及结果后，B 重新计量，有需要时继续走同一压缩流程。 |
| 本地异步 | A 以 21k 发出时，同时启动旧历史的压缩。若 A 的 1k 输出及工具结果在压缩期间提交，B 保留这些未被覆盖的消息。若候选与最新后缀合并为 17k，提交后发送 B。候选仍在运行时，26k 的 B 等到预算能够满足。 |

`Context` 的窗口计量和每次调用的 Usage 分开保存。异步例中，假设提供商确认 A 为 21k 输入、1k 输出，这两项记在 A。若本地摘要调用实际输入 18k、输出 1k，这两项记在压缩调用，即使其候选最终被丢弃。B 的预算按新视图的 17k 输入和本次输出预留检查。A 的输出进入 B 时归入 B 的请求计量。流式片段用于展示，最终 Usage 由适配器从提供商响应归一化。缺失字段保留未知。原生模式按协议区分生成和压缩用量，保留有无已包含在总量的语义。例如 Anthropic 的 `usage.iterations` 单列 `compaction`，其值表示压缩计算量，窗口观察使用 `message` 迭代。 [Anthropic Usage 定义](C:/Users/xiao6/go/pkg/mod/github.com/anthropics/anthropic-sdk-go@v1.81.0/betamessage.go:14206)

大载荷扩展沿用同一历史投影。`WithOffload` 注入 `ArtifactStore`，先写正文再提交带引用的消息，引用保存 ID、媒体类型和大小。请求可带有限预览和引用，工具按需获得限量读取能力。用户指令与附件分字段保存。恢复活动 ToolCall 时依引用读取原参数，缺失时结束该调用并保留失败记录。历史 Store 与 ArtifactStore 分别由宿主实现，孤立载荷可按会话引用回收。

### 可替换的 label 渲染系统

SDK 自动执行 offload、上下文压缩及引用维护，在需要生成模型可见文本时调用统一的 label 系统。调用方可以按语义名称覆盖默认渲染，后续增加的渲染场景复用同一机制。

```go
type Label struct {
    Name string
    Data any
}

type LabelRenderer interface {
    Render(label Label) (string, error)
}

func WithLabels(renderers map[string]LabelRenderer) Option
```

| 语义名称 | 数据契约 | 使用位置 |
| --- | --- | --- |
| `tool_output_offloaded` | 引用 ID、预览、大小、媒体类型、实际可用读取工具及参数说明 | 工具输出达到 SDK offload 条件后 |
| `input_offloaded` | 输入附件引用、预览、媒体类型和读取方式 | 输入附件自动 offload 后，用户指令另行保留 |
| `context_summary` | 摘要正文或引用、覆盖范围及来源说明 | 本地压缩生效后构建模型请求 |
| `turn_interrupted` | 中断归属和供模型使用的状态说明 | Context 投影需要携带中断信息时 |

SDK 为每个语义名称提供公开常量、具体的 Data 类型和默认 Renderer。名称与数据字段构成稳定契约，调用方可以改变标签名称、文本结构及说明措辞。`WithLabels` 复制覆盖表并与内置实现合并，未覆盖的项采用默认实现。配置在 Agent 构造后固定，共享 Renderer 应支持并发调用。空名称、空 Renderer 和不合法配置在构造时返回错误。渲染失败使本次请求准备返回错误。

例如 SDK 自动 offload 工具正文后，生成 `ToolOutputOffloadedData`，再用 `tool_output_offloaded` 选择 Renderer。默认可以产生 `<tool-output>...</tool-output>`，应用也可生成自己的 XML、Markdown 或纯文本结构。读取工具及参数说明来自当前会话实际可用的读取能力，由 SDK 填入数据。预览等外部内容由相应 Renderer 按输出格式转义。

```text
SDK 自动 offload / compact / 投影执行状态
    → 保存结构化引用、摘要或状态
    → 按语义名称选择 Renderer
    → label.Render 生成模型可见文本
    → Context 组装完整请求并计量
    → 模型 Client
```

Context 保存结构化数据，渲染文本是派生值。请求计量包含渲染生成的标签、预览和读取说明。label 配置版本或应用提供的稳定版本标识参与请求缓存键，恢复会话时解析所用版本或显式迁移后重新渲染。摘要覆盖的引用另行保存在 Context 的覆盖关系中，渲染时可继续提供读取信息。原生压缩产物按厂商协议保留并重放，label 渲染作用于 SDK 自己生成的模型可见文本。

## 5. 工具索引、审批与工作环境

建议让 `Tool` 最小契约由模型描述和执行组成。版本跟随注册项，Author、Usage 等作为可选展示资料。Agent 统一管理可用工具清单、黑白名单和自动审批策略，策略可以按调用参数给出不同判定。

```go
type Spec struct {
    Definition Definition
    Version    string
    Run        Handler
}

type Handler func(context.Context, CallContext, json.RawMessage) (Output, error)

type CallContext struct {
    SessionID   string
    TurnID      string
    CallID      string
    ExecutionID string
    Sandbox     Sandbox
    Workspace   WorkspaceBinding
}

type Output struct {
    Text     string
    IsError  bool
    Deferred bool
}
```

### 按每次请求解析工具能力

工具可来自 Agent 当前配置、Sandbox 中已经存在的能力、运行期间接入的服务及应用策略。Agent 构造时注入工具提供者，SDK 在每次准备模型请求时调用它，包括工具返回之后的再次生成。同一 Turn 的前后两次请求可以使用不同的工具集合。

### Agent 工具清单与 Workspace 归属

Agent 在选定的 Sandbox 中配置默认 Workspace，Session 可以显式选择工作区域，Turn 保存实际绑定。Workspace 描述工作目录和关联资源，Sandbox 暴露实际环境能力和版本。工具的可用清单、拒绝规则和自动审批由 Agent 的一份动态策略统一管理。

| 数据 | 归属及用途 |
| --- | --- |
| 可用工具清单和授权规则 | Agent。声明该 Agent 允许使用或申请的工具，运行期间可更新。 |
| 环境和已存在能力 | Sandbox。工具发现使用 WorkspaceBinding 中的目录和资源，执行使用同一环境的文件和命令能力。 |
| 已加载选择 | Session。记录本次会话通过任务进展或 LLM 申请选中的工具，可跨该会话的多个 Turn 延续。 |
| 实际声明的 Toolset | 每个模型请求。保存名称、schema、实现身份和版本，校验该响应的调用。 |

Agent 清单的更新影响使用该 Agent 的会话，Session 的加载选择影响当前会话。加载选择保存工具身份及版本约束，恢复或每次请求准备时重新验证。当前环境失败通过工具结果呈现。审批规则集中在 Agent，Workspace 的能力解析负责实际环境可用性。

```go
type ToolProvider interface {
    Resolve(ctx context.Context, input ToolResolveContext) (ToolSnapshot, error)
}

type ToolResolveContext struct {
    SessionID      string
    TurnID         string
    AgentRevision  string
    Workspace      WorkspaceSnapshot
    Loaded         []ToolSelection
    Model          model.Info
}

type ToolSnapshot struct {
    Revision string
    Tools    []Spec
}

func WithToolProvider(provider ToolProvider) Option
```

SDK 的默认提供者读取当前 Agent 工具清单与 Session 加载选择，结合 Sandbox 在所选工作区域内提供的能力，按当前策略、可用性及模型能力产生集合。Agent 可配置始终加载的基础工具和允许按需加载的工具。应用可以替换或组合提供者，静态工具列表也可以作为其中一个来源。名称冲突由提供者的显式映射规则解决，无法确定的同名实现返回配置错误。

**给 LLM 的 tool index** 由本次 `ToolSnapshot` 中的 `Definition{Name, Description, InputSchema}` 生成。SDK 保存名称、schema、实现身份和版本，并在模型调用记录中关联该快照。描述和执行处理器来自同一解析结果。准备计量期间若收到 Agent、Sandbox 能力或工作区绑定版本变化，废弃本次准备结果并重新解析。提供者自己的版本信息用于核对外部配置。

本次响应只允许调用本次请求实际声明的名称。已发出的请求继续使用其快照，执行时再次检查当前环境和授权。若对应实现已撤销、环境能力失效，或无法恢复要求的版本，返回可供模型处理的工具不可用结果。模型调用请求 A 声明的工具不能在执行时直接替换为同名的新实现。审批期间配置变化时，允许决定仍须通过版本和当前能力校验。下一次生成重新解析工具，模型据此调整后续操作。

工具集合发生变化时，Context 失效工具相关的 label 和计量缓存，并按新工具 schema、读取说明和当前历史重算请求。后台压缩仍可对未改变的历史生成摘要，候选应用时使用当前工具快照计量。原生续接由适配器同步工具变化，必要时从可重放状态重建。offload 引用关联的读取能力也在该阶段核对，SDK 保留可解析该引用的读取路径，或返回明确的引用不可读错误。

### 响应处理到下一次请求的统一入口

```text
LLM 返回响应
    → 按所属请求快照校验工具调用
    → 执行工具、处理审批或动态加载申请
    → 提交结果和 Session 加载选择的变化
    → 进入下一次 Preparing
    → 解析最新 Agent 清单、Workspace 能力与 Session 加载选择
    → 生成本次 Toolset 和 label → Context 计量及压缩 → 发送请求
```

动态清单的决策入口集中在每次 `Preparing`。解析器可以基于已经提交的会话执行状态决定本次选用哪些工具。循环接收模型响应后先完成其对应的执行及结果提交，随后进入同一准备路径。用户输入、工具结果、审批完成和环境变化都可以成为下一次解析所依据的状态。

### LLM 主动申请动态加载

SDK 可以提供 `load_tools` 作为基础工具，名称和描述可配置。Agent 清单允许该基础工具时，模型可以按工具名或能力申请加载。发现工具只返回 Agent 允许发现的目录，加载器从 Agent 允许申请的范围和当前 Workspace 能力中解析。

1. 模型调用 `load_tools`，例如申请数据库查询能力。该加载器本身属于这次请求实际声明的工具。
2. SDK 校验申请参数，按 Agent 策略判定允许、拒绝或需要审批。允许加载并不自动授予目标工具的执行权限。
3. 允许后解析工具身份和版本，将选择变更及该调用的结果消息一起提交。结果说明哪些能力已可供下一次请求解析，失败项给出明确原因。
4. 下一次 `Preparing` 读取最新选择并再次核对 Agent 清单和 Workspace，生成包含目标工具 schema 的 Toolset，然后重新计量请求。
5. 模型拿到目标 schema 后才发起目标工具调用，SDK 根据该次具体参数执行 Agent 的自动审批策略。

同一响应若同时调用加载器和此前未声明的目标工具，目标调用无法通过原请求快照校验。加载过程中 Agent 撤销目标工具或 Workspace 能力失效，提交前重新核对相关版本，下一次准备也继续验证。重复加载同一身份合并为一个选择。需要释放选择时可以由 SDK 控制入口或基础管理工具提交卸载变更，后续请求按最新选择生成。

### Agent 自动审批

Agent 的工具策略对调用作出 `Allow`、`Deny` 或 `Ask` 判定，依据包括工具身份、版本和经过校验的参数。允许规则匹配时直接执行，拒绝规则匹配时生成拒绝结果，需要人工决定时创建审批。黑名单优先，未匹配规则采用 Agent 明确配置的默认判定。动态解析器和执行授权共享同一策略身份及版本，清单决定哪些工具允许进入请求，参数规则决定本次操作如何执行。

执行前读取最新 Agent 策略，同时核对原请求声明的工具身份。撤销可以阻止尚未开始的操作。已批准的调用绑定原参数摘要、实现版本和 Workspace 归属，审批结束时校验当前策略及环境仍允许这次执行。已经进入 Handler 的调用通过 context 协作取消，结果按实际执行情况记录。

执行顺序固定为查本次工具快照 → 验证调用 ID 和参数 → 请求授权 → 记录开始 → 注入环境 → 执行 → 原子提交状态与结果消息。首版按模型给出的顺序串行执行。工具结果按 `ReplyTo` 关联调用 ID，同一模型响应声明的所有调用都有终态结果后才继续请求模型。授权拒绝和明确的工具业务错误转成带错误标记的工具结果，模型可以据此作答。输入 schema 供模型生成参数，工具验证器负责实际参数和业务约束。响应中未知工具、重复 ID 或结构畸形属于 `ErrModelResponse`，整个响应验证通过后才产生待执行记录。

Agent 注入 Sandbox 和 Workspace 配置来源，Session 创建或恢复时解析工作区域绑定，工具执行时使用同一 Sandbox 的能力。稳定的 `ExecutionID` 供有幂等能力的外部系统关联请求。工具共享实例只持有自身配置。 [工具骨架](tool.go) · [当前执行骨架](venv.go)

授权可给出允许、拒绝或等待。Agent 配置的授权器可以按工具和参数自动放行，缺少授权策略的工具调用默认得到拒绝结果。等待时先提交审批 ID、原始参数摘要、工具版本和期限，再对外发布事件。`ResolveApproval` 用审批 ID 提交决定，校验审批仍有效且绑定相同的执行。重复同一决定幂等，冲突决定报错。

默认工具在 `Handler` 返回 `Output` 时结束。外部执行器用 `ExecutionID` 提交任务，得到接受确认后返回 `Deferred`，Core 提交等待状态和期限，再接受 `ReportToolResult`。报告带 TurnID、CallID、ExecutionID 和终态结果。外部回报早于等待状态时返回可重试状态，宿主保留报告至成功提交。相同终态报告幂等，冲突报告报错。取消后的报告只能用于核对旧执行。

## 6. Sandbox 内的 Workspace

### 归属和接口划分

Agent 在 Sandbox 中选择自己的 Workspace。Sandbox 是实际运行环境，可以由容器、gbash、本机或远端实现。Workspace 描述该环境中的主要工作目录和关联资源。同一个 Sandbox 中可以有多个 Agent，各自使用不同 Workspace。

| 对象 | 定义形式 | 职责 |
| --- | --- | --- |
| Sandbox | 接口 | 提供环境身份、文件访问和命令执行能力。 |
| FileSystem | 接口 | 由读取、写入、目录操作等小接口组合，适配内存、本地或远端存储。 |
| Executor | 接口 | 在同一 Sandbox 中执行脚本或命令，提供输入输出和退出状态。 |
| Workspace | 结构体 | 保存主要工作目录、关联资源、身份和配置版本。 |
| WorkspaceResolver | 接口 | 按 Sandbox 的路径语义验证并解析 Workspace。 |
| WorkspaceBinding | 结构体 | 保存本次执行实际采用的 Sandbox 和 Workspace 绑定结果。 |
| WorkspaceProvider | 可选接口 | 根据会话或任务动态选择 Workspace 配置。 |
| Sandbox 生命周期 | 可选的小接口 | 按后端需要提供创建、关闭、快照和恢复能力。 |

```text
Sandbox（容器 / gbash / 本机 / 远端）
    └─ 文件系统与命令执行能力
         ├─ /projects/keel
         ├─ /shared/docs
         └─ /data/sample.csv

Agent
    ├─ Sandbox 绑定
    ├─ Workspace 描述
    │    ├─ WorkingDir = /projects/keel
    │    └─ Resources = /shared/docs、/data/sample.csv
    └─ 动态工具清单与审批策略
```

### Sandbox 的能力接口

```go
type Sandbox interface {
    ID() string
    Files() FileSystem
    Executor() Executor
}

type Executor interface {
    Exec(ctx context.Context, request ExecRequest) (ExecResult, error)
}

type SandboxCloser interface {
    Close(ctx context.Context) error
}
```

FileSystem 按读取、写入、目录查询等需要拆分小接口。Go 的 fs.FS 可以作为只读适配的基础，SDK 补充写入等需要的能力。文件工具和 Executor 必须访问同一份文件内容。例如 gbash 使用内存文件系统时，文件工具通过该文件系统读写。容器文件访问和容器 exec 关联同一容器实例。路径规则由具体 Sandbox 统一解释。

Executor 承接原 Venv 的命令执行职责。执行请求携带目录、脚本或命令、输入输出和执行参数。需要持久 shell 状态的实现提供独立的执行会话能力，实例默认按 Session 隔离。创建方管理 Sandbox 生命周期，借用同一 Sandbox 的多个 Agent 在单个会话结束时释放各自句柄，共享环境由其拥有者关闭。

### Workspace 数据与解析接口

```go
type Workspace struct {
    ID         string
    Revision   string
    WorkingDir string
    Resources  []ResourceBinding
}

type ResourceBinding struct {
    Name string
    Path string
}

type WorkspaceResolver interface {
    Resolve(ctx context.Context, sandbox Sandbox, workspace Workspace) (WorkspaceBinding, error)
}

type WorkspaceBinding struct {
    SandboxID         string
    SandboxGeneration string
    WorkspaceID       string
    WorkspaceRevision string
    WorkingDir        string
    Resources         []ResolvedResource
}

type ResolvedResource struct {
    Name string
    Path string
}
```

Workspace 的所有路径都属于绑定的 Sandbox。WorkingDir 使用该 Sandbox 内的绝对路径，Resources 可以关联主要目录之外的文件或目录，名称在本配置中唯一。Resolver 验证工作目录存在且为目录，检查资源名称和目标，并归一化路径。需要的资源创建或挂载由 Sandbox 后端完成，解析失败向调用方返回具体错误。

SandboxGeneration 用于识别环境重建后的实例，由支持恢复的后端元数据提供。无法确认原环境时重新建立绑定并核对活动调用。WorkspaceRevision 标识配置变化，普通文件写入独立记录文件版本或内容摘要。配置及绑定中的切片对外返回独立副本。

```go
var workspace = Workspace{
    ID:         "keel-development",
    Revision:   "v1",
    WorkingDir: "/projects/keel",
    Resources: []ResourceBinding{
        {Name: "docs", Path: "/shared/docs"},
        {Name: "sample", Path: "/data/sample.csv"},
    },
}
```

### 动态选择与 Agent 注入

```go
type WorkspaceProvider interface {
    Resolve(ctx context.Context, input WorkspaceContext) (Workspace, error)
}

type WorkspaceContext struct {
    AgentID   string
    SessionID string
    SandboxID string
}

func WithSandbox(sandbox Sandbox) Option
func WithWorkspace(workspace Workspace) Option
func WithWorkspaceProvider(provider WorkspaceProvider) Option
```

常规调用直接提供 Workspace 配置，SDK 使用静态默认 Provider。应用需要按任务或会话选择目录时，注入 WorkspaceProvider。Provider 返回配置，WorkspaceResolver 将配置解析成绑定，SDK 提供默认 Resolver。Agent 保存 Sandbox 绑定与 Workspace 配置来源，Session 保存实际实例和 WorkspaceBinding。Session 显式覆盖工作区时仍在选定的 Sandbox 中解析。

WorkspaceSnapshot 供 Prompt 和 ToolProvider 读取，包含绑定副本及 Sandbox 当前能力版本。工具调用上下文另提供 Sandbox 实例和 WorkspaceBinding。文件工具取 Sandbox.Files，命令工具取 Sandbox.Executor，路径基准从 WorkspaceBinding 取得。工具清单、黑白名单和自动审批全部由 Agent 管理。

### 路径和 shell 状态

文件工具的相对路径从 WorkingDir 解析。资源名通过 Resources 映射到明确路径，绝对路径按 Sandbox 文件系统语义解析。WorkingDir 表示主要工作位置，访问范围由 Agent 工具策略及后端实际能力确定。符号链接和规范化目标由 Sandbox 文件接口解析，审批记录保存绑定身份及解析后的目标。

shell 会话初始化时以 WorkingDir 为当前目录。cd 可以改变该 shell 会话的目录，Workspace 的 WorkingDir 保持配置值。文件工具继续按工作区目录解析相对路径。命令工具的描述和结果需要表达当前 shell 目录，使模型能正确使用相对路径。需要一起切换时，由显式工作区切换操作更新绑定，并按执行器能力更新或重建 shell 会话。

解释器支持逐命令回调时可以在实际操作前检查 Agent 策略，其他执行器按整个执行请求审批。Executor 声明其支持的能力，脚本执行的实际结果记录在对应工具调用中。

### 变更、恢复与 Context 联动

目录或资源绑定变更生成新 Workspace Revision。SDK 在请求准备边界解析并提交新绑定，刷新相关 label、工具发现和请求计量缓存。新 Turn 的 Prompt 使用新快照，活动 Turn 默认保留已提交的 system 快照。在途工具调用继续关联原绑定。等待审批的调用在执行前核对绑定和实际目标，变更影响该操作时重新判定。

恢复入口先连接保存的 Sandbox，再由 Resolver 解析 Workspace 配置。环境、工作目录或资源丢失时返回可判断的恢复错误。文件正文由实际后端保存，Session 保存配置、身份及必要版本。历史工具调用引用当时的绑定，用于核对结果和审批。

```text
SDK 入口选定 Sandbox 与 Workspace 配置
    → WorkspaceResolver 验证工作目录和关联资源
    → Session 保存 WorkspaceBinding
    → Prompt 使用工作区快照
    → ToolProvider 结合 Sandbox 能力和 Agent 策略生成工具集
    → 文件工具从 WorkingDir 解析路径，Executor 使用同一环境
    → 工具结果进入 Context，下一请求重新解析能力并计量
```

## 7. Session 与 Turn 的状态同步

### Turn 返回转移，Session 统一提交

`turn.go` 根据当前 Turn 和输入信号计算下一步。信号可以是模型响应、授权判定、审批决定、工具结果、超时或取消。`Turn.advance(signal)` 返回一个转移计划，包含下一状态、要写入的调用或消息记录，以及提交成功后要执行的动作。`loop.go` 接收这些信号并调用 `advance`，因此同一活动 Turn 的状态推进有一个顺序。等待外部操作的工作任务只向循环投递结果。

| 状态 | 所有者与含义 |
| --- | --- |
| `Turn.Status` | 持久化的单轮进度，含 `Preparing`、`Compacting`、`Generating`、`ExecutingTools`、`WaitingApproval`、`WaitingToolResult` 和终态。 |
| `Session.ActiveTurnID` | 持久化的活动 Turn 引用。开始一轮时设置，终结该轮时清空，与 `Turn.Status` 同批提交。 |
| `Session.Status` | 从同一份快照中的 `ActiveTurnID` 和活动 Turn 状态计算，对外可读。无活动 Turn 为 `Idle`，准备、压缩、生成和工具执行统一为 `Active`，两个等待状态各自映射。 |
| `Run` 生命周期与输入队列 | 当前进程记录循环占用、是否接收输入及普通和即时队列。是否在执行 `Run` 和是否有输入排队可以独立查询。进程下线后，持久 Session 仍可能处于等待审批。 |
| 后台压缩 | 会话记录压缩任务 ID 和执行状态。异步任务运行时，Turn 仍可处于 `Generating` 或 `ExecutingTools`。当下一请求超限并等待压缩时，Turn 进入 `Compacting`。 |

`Session.Status` 可以由 `Snapshot` 返回。它由同一修订版的状态计算，通知也带提交后的 `Session.Status` 和关联的 `Turn.Status`。如果 Store 需要按状态筛选会话，可以在 `Commit` 同一事务中更新查询索引。状态的推导规则集中在 Session，索引和通知使用同一个计算结果。

```go
type SessionStatus struct {
    Phase        SessionPhase
    ActiveTurnID TurnID
    ApprovalID   ApprovalID
}

type turnTransition struct {
    Next   turnState
    Change turnChange
    After  []turnAction
}

func (t Turn) advance(signal turnSignal) (turnTransition, error)
```

`turnState` 包含本轮状态以及当前等待的审批或调用引用。`turnChange` 表达该次变更对应的持久化事实，例如创建审批、追加消息或记录工具结果。`turnAction` 表达提交完成后才能启动的工作。`Snapshot` 的状态字段供应用读取，转移计划属于 Core 内部契约。

### 工具申请权限时的同步

| 步骤 | Turn | Session | 同批记录或提交后的动作 |
| --- | --- | --- | --- |
| 模型提交有效工具调用 | `ExecutingTools` | `Active` | 整批工具调用持久化。开始验证并授权当前工具。 |
| 授权器要求人工审批 | `WaitingApproval` | `WaitingApproval` | 创建审批记录，含审批 ID、期限、CallID、参数摘要和工具版本。提交后发布 `ApprovalRequested`。 |
| 审批允许 | `ExecutingTools` | `Active` | 提交审批决定和工具待执行状态。工具开始前再提交执行记录，提交成功后启动 Handler。 |
| 审批拒绝或超时 | `ExecutingTools` 或 `Preparing` | `Active` | 同批保存决定和对应工具错误结果。仍有待处理工具时继续执行，结果已收齐时准备下一次模型请求。 |
| 等待期间收到即时输入或取消 | `Interrupted` | `Idle`，随后新输入可使其进入 `Active` | 同批清除活动 Turn 引用并关闭审批。旧审批回报得到明确终态。 |

实现上循环按 `校验信号归属 → 计算下一状态与提交批次 → Store.Commit → 更新内存及 Context → 发布通知和执行后续动作` 推进。Store 提交失败时保留最后已确认状态，停止本次 `Run` 并按 OperationID 恢复核对。`ResolveApproval` 进入同一命令通道，与即时输入、取消和超时竞争时，以循环接受并提交的转移为准。处理决定时也校验过期时间。成功回执在提交后发出，重复提交相同决定返回既有结果。

这种方式保留“Turn 把变更往上交”的分工。交给 Session 的是一次转移及相关事实，读取方通过快照观察已经一起提交的结果。

### Turn 状态图与调度

```mermaid
stateDiagram-v2
    [*] --> Preparing: 提交用户输入和 TurnStarted
    Preparing --> Generating: 请求已计量并提交调用记录
    Preparing --> Compacting: 预算触发压缩
    Compacting --> Generating: 候选生效或原请求仍可发送
    Compacting --> Preparing: 活动视图已变更
    Preparing --> Failed: 无有效预算或请求超限
    Compacting --> Failed: 没有满足预算的候选
    Generating --> Completed: 最终回复
    Generating --> Preparing: 原生压缩已提交并要求续接
    Generating --> ExecutingTools: 工具调用批次
    ExecutingTools --> WaitingApproval: 等待授权
    WaitingApproval --> ExecutingTools: 决定或审批超时
    WaitingApproval --> Preparing: 拒绝或超时补齐最后一条结果
    ExecutingTools --> WaitingToolResult: 等待外部结果
    WaitingToolResult --> ExecutingTools: 工具状态已确认
    WaitingToolResult --> Failed: 到期仍无法确认
    ExecutingTools --> Preparing: 本批结果已收齐
    Generating --> Failed: 模型调用失败
    ExecutingTools --> Failed: 执行结果不确定
    Generating --> Interrupted: 取消或即时输入
    ExecutingTools --> Interrupted: 取消或即时输入
    WaitingApproval --> Interrupted: 取消或即时输入
    WaitingToolResult --> Interrupted: 取消或即时输入
    Preparing --> Interrupted: 取消或即时输入
    Compacting --> Interrupted: 取消或即时输入
```

**普通输入**在空闲时按 FIFO 取出。取出后一起提交输入消息、`TurnStarted` 和本轮绑定，再准备第一条模型请求。模型返回工具调用时，提交助手调用消息与整批 `pending` 记录，逐个推进工具，收齐结果后重新生成。`FinishStop` 和最终助手消息一起提交为完成。截断、内容过滤和调用次数上限均对应可识别的失败原因。会话级预算可以累加每轮 Usage，Turn 级次数限制涵盖主模型请求与工具执行。

**即时输入**进入 `inputQueue` 后通知 Session。循环把此次收到的即时消息作为一组调度，只打断当前活动 Turn 一次，该组其余消息按顺序开启各自的 Turn。组内尚未取出的消息仍可修改或取消。运行中到达的新一组即时消息可以触发下一次打断。由于模型调用、工具调用和审批等待都可能阻塞，循环把阻塞动作交给可取消的工作任务，并同时接收输入、控制命令和工作完成通知。显式取消与即时打断共用 Turn 的取消路径。取消提交成功后使旧 Turn 的生成结果失效，再开始新 Turn。

异步完成通知携带 `TurnID`、操作 ID 和尝试 ID。提交前由循环核对归属。旧模型响应直接丢弃。旧工具确认的结果可以追加到旧执行的核对记录，当前模型请求仍通过完整批次规则重建。取消是协作式的。单 Session 工具执行保持串行，取消后仍在运行的本地工具占用工具执行槽，直到返回。新 Turn 可以先请求模型，需要执行工具时等待槽释放或达到本轮期限。`Run` 返回时若还有本地工具在执行，宿主保留同一 Session 的执行占用，工具退出之后才允许重新运行。模型任务也使用有界执行槽，防止不响应取消的 Client 因反复打断积累任务。

## 8. Dispatch、流式输出和宿主集成

```go
type Dispatch interface {
    Publish(context.Context, Notification) error
}
```

流式接口定义在 `agent/model`。

```go
type StreamClient interface {
    Stream(context.Context, Request) (Stream, error)
}

type Stream interface {
    Next(context.Context) (Delta, error)
    Close() error
}
```

模型流由 Client 适配器归一化为文本增量、工具参数增量和最终结束信息。SDK 收集工具参数，直到完整响应通过验证才创建工具执行记录。流中断时，临时文本可以继续展示为未完成输出，最终历史通过已提交的 `TurnFailed` 判定。工具参数的中间增量留在模型适配链路，CLI 或 SSE 可以消费文本和状态。

`Notification` 载有 `Event` 或 `Delta`。`Event` 在提交后发布，带 Session 内单调 `Seq` 和关联的 TurnID。典型事件是 `TurnStarted`、`AssistantMessage`、`ApprovalRequested`、`ToolFinished`、`TurnFinished`。`Delta` 带 TurnID、ModelCallID 和该响应内部的偏移，可用于即时渲染。Dispatcher 使用独立的有界队列，队列溢出记为 `ErrDispatchLagged`，其错误与 Run 的执行结果一并返回。宿主可将实时通知分发到各客户端。SSE 重连先注册实时缓冲，再从客户端的最后一个 `Seq` 调用 `Events(after, limit)` 补历史，随后合并缓冲并按 `Seq` 去重。检测到序号缺口时重新回读，也可随心跳主动回读以补到未实时送达的最后一个事件。临时增量随连接失去，重连后以最终已提交消息重建界面。文件、SSE 和 CLI 都可以采用这套事件契约。

CLI 的 Source 读取用户输入并提交到队列，输出订阅消费回复。Web 应用把请求交给对应 Session 的 HTTP Source，查询、审批和活动 Turn 取消使用 Session 控制入口。宿主管理 Session 的运行 ctx，HTTP 输出流断开只结束订阅。SDK 的同步入口可以用一次性 Source 入队一条消息，收尾后从该消息对应的 Turn 读取结果。

下面演示显式打开已有 Session，再用 `SourceFunc` 提供一条消息。独立的单次对话入口可直接从本次输入构造运行状态。

```go
func runExample(
    ctx context.Context,
    primary model.Binding,
    toolProvider core.ToolProvider,
    authorize tool.Authorizer,
    store core.Store,
    publish core.Dispatch,
    sessionID core.SessionID,
    question string,
) (core.Snapshot, error) {
    agent, err := core.New(primary,
        core.WithPrompt(core.StaticPrompt("你是文档助手，使用已提供的工具核对答案。")),
        core.WithToolProvider(toolProvider),
        core.WithAuthorizer(authorize),
        core.WithStore(store),
    )
    if err != nil {
        return core.Snapshot{}, err
    }
    session, err := agent.OpenSession(ctx, sessionID)
    if err != nil {
        return core.Snapshot{}, err
    }
    source := core.SourceFunc(func(ctx context.Context, input core.InputWriter) error {
        _, err := input.Enqueue(ctx, core.QueuedMessage{
            Value: core.InputMessage{
                Message: message.Message{Role: message.User, Text: question},
            },
        })
        return err
    })
    if err := session.Run(ctx, source, publish); err != nil {
        return core.Snapshot{}, err
    }
    return session.Snapshot(ctx)
}
```

## 9. Store、恢复与失败语义

```go
type SessionReader interface {
    Load(context.Context, SessionID) (Snapshot, error)
}

type SessionWriter interface {
    Create(context.Context, SessionRecord) error
    Commit(context.Context, SessionID, Commit) (Revision, error)
}

type EventReader interface {
    Events(context.Context, SessionID, EventSeq, int) ([]Event, error)
}

type Store interface {
    SessionReader
    SessionWriter
    EventReader
}
```

`Snapshot` 包含会话头、历史、Turn/调用记录、已生效摘要和未完成操作。`Commit` 带 `ExpectedRevision`、稳定的 `OperationID` 和本次变更。原子写入对应的事实、修订号和事件序号。重发同一批次返回原版本。同 ID 内容冲突报错。提交前复制可变数据，对外读取返回独立快照。首版要求宿主保证每个持久 Session 同时只有一个运行实例。版本检查发现冲突时停止 Session，生产者用同一 `OperationID` 核对有歧义的提交结果。

| 恢复时的最新提交 | 行为 |
| --- | --- |
| 已保存的空会话或上一轮已结束 | 使用打开入口读取到的会话头、历史及摘要，等待下一条输入。 |
| 源消息只进入内存队列 | 支持重投的适配器重新交付未确认的消息。HTTP client 可以使用同一 ID 重试。 |
| 输入或工具结果已提交，下一次模型调用还未开始 | 按保存的 Turn 绑定重建请求并继续。Source 重投相同的消息 ID 时确认既有记录。 |
| ModelCall 已开始，结果未提交 | 记录上次调用结果未知。只有策略允许且仍有预算时创建新尝试，独立记录潜在的重复用量。 |
| 审批等待中 | 恢复同一审批 ID 与期限，活动 Turn 和 Session 都显示 `WaitingApproval`。过期按拒绝产生匹配结果。 |
| 本地压缩开始，生效记录未提交 | 恢复此前生效的摘要，将这次压缩标记为中断，后续准备请求时重新计算预算。 |
| 压缩生效，下一次模型调用还未开始 | 从已提交的本地摘要或原生续接状态及未覆盖消息重建下一次请求。 |
| 工具尚未进入执行 | 恢复所属模型请求的工具快照，核对原版本及当前环境、授权。能力失效时产生工具不可用结果，后续生成重新解析工具。 |
| 工具标记 `running`，终态缺失 | 标记为 `unknown`。等待外部执行器确认，或者结束该 Turn。自动重放仅供具备同一 `ExecutionID` 幂等协议且显式启用恢复的适配器。 |
| 工具结果已提交，事件尚未送出 | 从事件序号回读。模型和工具从已提交状态继续。 |

失败分三层。模型参数或响应非法、预算超限等使当前 Turn 失败。工具拒绝或显式业务失败生成配对结果。工具已进入处理器后出现取消、崩溃或结果丢失时记录 `unknown`，Core 结合宿主回报决定继续或结束。Store 失败由 `Run` 返回，防止 Session 在提交结果不明时开启下一步外部操作。适配器可将超时、限流、鉴权和协议错误映射为可判断的错误，宿主策略据此选择是否为模型请求发起新尝试。错误持久化使用稳定类型与安全摘要。

## 10. 实现顺序和验收场景

1. **组装最小闭环。** 合并 `core` 与已有 `agent/model`、`agent/message`、`agent/tool` 的公共契约。验证构造时缺失 Prompt 报错、静态和动态 Prompt 都能进入请求、本轮工具循环只构建一次、下一轮采用新快照，以及取消后迟到的 Build 结果无法应用。用一次性 Source 和 fake Client 验证本次消息进入请求，Agent 选择的绑定被同一轮所有模型调用使用，工具 schema 发给模型，两个结果按 ID 配对，最终回复只结束本轮。用带读取计数的假 Store 验证独立单次对话与新建空会话都跳过历史读取，打开已有会话时才恢复历史，接收已经打开的 Session 时直接复用运行状态。旧 `agent.Run` 的迁移可以在行为对齐后决定。
2. **把事实提交接入循环。** 实现内存 Store、快照、事件序号和版本检查。覆盖工具开始前的提交失败、结果已产生而提交失败、相同操作重报，以及打开有待处理调用的会话。验证同一 Turn 内 Agent 配置或 Sandbox 能力更新后下一次请求采用新工具集合，审批期间工具撤销后不再执行，后台压缩候选按最新工具 schema 计量。验证 Source 消息在提交后才确认，重投同一 ID 只形成一个 Turn。
3. **补齐调度与控制。** 验证通用队列的 FIFO、批量取出和关闭排空，并分别用输入、模型结果和通知值测试。覆盖优先插入、同批即时输入、采集候选后改单或撤回、正式取出与队列修改竞争，以及 Source 返回后仍有待处理审批。覆盖晚到的模型和工具结果，并用假的 Store 验证审批与主动取消对两层状态的提交。使用受控的假 Client 和工具回调验证顺序，避免依赖定时休眠。
4. **完成 Context 计量、压缩与恢复。** 仅切换公开模式，用假适配器覆盖原生暂停续接、显式端点、续接 ID 和可重放产物。验证只移出确认已覆盖的运行时正文、仍能按调用 ID 接收工具结果、下一次请求只追加未消费内容，以及未知原生窗口计量。验证同步和异步分别按冻结视图和最新视图重算，覆盖范围变化时丢弃候选，超限时等待，并记录已发生的摘要 Usage。覆盖提交失败和重启恢复。
5. **验证 Sandbox 和 Workspace。** 覆盖内存及本地文件能力、工作目录校验、独立文件和目录资源、资源重名、相对路径解析、shell 当前目录变化、共享 Sandbox 的多个工作区、动态 Provider 和审批期间绑定变化。验证文件工具与命令执行看到同一内容，以及环境或工作目录丢失的恢复错误。
6. **接入 Source 适配器和模型输出。** 用 HTTP handler、临时文件和假订阅客户端验证三种 Source 的交付、背压、取消和结束。用本地 fake HTTP 验证模型协议映射、取消和流式响应结束，验证 SSE 断线后按事件序号追读。

现有 `agent.Run` 的 `model.Request`、`PrepareFunc`、工具调用 ID 配对和 `FinishReason` 校验可以直接作为实现基线。`core` README 中的即时输入、压缩、continuation 与大载荷引用仍是设计项。首个可运行版本的验证点集中在同一套公开入口能够可靠完成一个带工具的 Turn。 [现有循环](../agent.go#L103) · [上下文准备契约](../context/prepare.go) · [现有 core README](README.md)
