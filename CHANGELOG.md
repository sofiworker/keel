# Changelog

本仓库遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本遵循 [SemVer](https://semver.org/lang/zh-CN/)。v0.x 阶段 API 允许破坏性变更，但每个破坏性变更必须记录在对应版本节。

## [Unreleased]

### Fixed

- `agent`：Session 创建失败时不再把不存在于 Store 的 Session 留在 Agent 内存中；切换 Session 时输入队列按 Session ID 隔离。
- `agent`：模型以 `length` 或 `filtered` 结束时保存可识别的失败原因、结束原因、Usage 和实际模型；新增 `ErrModelLength` 与 `ErrModelFiltered`。
- `net.Listener.Close` 保留已由 `Accept` 返回的活动连接，并在这些连接关闭后退出 reactor；同时回收尚未交付的连接。
- `agent`：`InputWriter.Enqueue` 对未知 `ModelID` 直接返回 `ErrModelBindingUnavailable`；绕过校验进入循环的此类输入记为失败的 Turn 并 Ack，不再让 `Run` 退出并丢弃该输入。
- `agent`：审批决定之后工具策略发生变更时，该调用以新增的 `ErrApprovalStale` 结果记为拒绝，不再改写已决定的 Approval 导致 `ErrCheckpoint` 停止会话。
- `agent`：`Run` 被取消后队列中尚未处理的输入保留到下一次 `Run`，新的 Source 也能继续写入，不再返回 `ErrClosed`。
- `agent`：`Chat` 结束后恢复 Agent 原有的会话、Context 与输入队列，后续 `Run` 继续写入 Store，`Events` 也不再返回 `ErrUnsupportedCapability`。
- `agent`：`read_artifact` 的参数或读取错误作为工具错误结果返回给模型，不再让整轮以 `ErrExecutionUnknown` 失败。
- `agent`：模型不支持工具时跳过 offload 且不注入 `read_artifact`，超过 32KB 的输入不再以 `ErrUnsupportedCapability` 失败。
- `agent`：`Enqueue` / `EnqueueBatch` 不再改写调用方 `Message.Parts`；`ReplacePending` 与入队共用校验、data URL 规范化和去重摘要。
- `agent`：Dispatch 消费方变慢时事件（包括 `TurnFinished`）不再丢失，只丢弃超出 `Limits.QueueCapacity` 的流式增量，并以 `ErrDispatchLagged` 报告。
- `agent`：`AuthRoundTripper` 在认证失败时关闭请求体，符合 `http.RoundTripper` 约定。

### Changed

- `agent`：新增 `Agent.NewSession`，公开使用 `WithSessionModel` 和 `WithSessionWorkspace` 创建并选择 Session。
- **破坏性变更：** `http.RequestOf.Data` 移除 context 参数。请求体解码统一使用 handler、`Request.Context()` 与 `Request.Raw.Context()` 共享的上下文；调用方将 `req.Data(ctx)` 改为 `req.Data()`。
- **破坏性变更**　`http`、`poller`、`resolver` 迁入 `net/`。流处理、转发、抓包、报文和主机网络子包分别归入 `net/stream/`、`net/gateway/`、`net/capture/`、`net/packet/` 和 `net/netinfo/`。调用方需按[迁移指南](docs/zh-CN/migration.md#网络包导入路径)更新导入路径、测试命令和 CI 配置。
- **破坏性变更：** 移除 `github.com/sofiworker/keel/agent/id` 子包（`id.NewV7()`）。UUID v7 生成收敛为 `agent` 包内部实现（`agent/id.go`），不再导出；google/uuid 改编代码的 BSD 许可证随实现保留在 `agent/LICENSE.uuid`。依赖 `id.NewV7` 的调用方需自备 UUID v7 生成器（如 google/uuid）。
- **破坏性变更：** 项目更名为 Keel，根 module 从 `github.com/sofiworker/gk` 迁移到 `github.com/sofiworker/keel`，4 个独立的 `otel/adapters/*` module 同步迁移。使用者需更新 Go import 和 `go.mod` 中的旧路径，然后运行 `go mod tidy` 与项目测试；包目录与导入路径的后续调整见[迁移指南](docs/zh-CN/migration.md)。
- OpenTelemetry 适配器默认 instrumentation scope 名称改为 `github.com/sofiworker/keel/otel`；依赖旧名称的查询需更新，或通过 `WithInstrumentationName` 显式保留原名称。
- 文档统一为英文 README.md、中文 README.zh-CN.md 与 docs/、docs/zh-CN/ 同名主题页；原包内 README 迁入文档目录，补充入门、架构、平台、迁移和开发导航。
