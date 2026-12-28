# Go 库开发规范

[English](../../development/backend-standards.md) | **简体中文** | [项目开发约束](README.md) | [文档目录](../README.md)

Keel 提供可独立使用的 Go 包。先明确调用方需要的行为，再对照[包职责与依赖边界](../architecture.md)，
把改动放到负责该行为的最小范围内。

## 包与公开 API

- 相关实现与测试放在一起。有独立职责再拆包，需要限制导入范围时使用 `internal/`。
  避免堆积通用 `utils`、预建空目录或照搬业务服务的分层。
- 优先定义小接口，按需组合。调用方需要据此判断时，导出常量、哨兵错误或错误类型。
  公开 API 写清默认值、零值语义、资源归属和并发保证。
- 可选配置优先沿用包内的函数式选项。例如 [`config.New`](../../../config/config.go)
  接收 `config.WithFile(path)` 和 `config.WithEnvPrefix(prefix)`。测试省略选项和显式设置的行为，
  适用时覆盖非法输入和选项优先级。
- 函数应能独立测试。局部变量和未导出标识符用 `camelCase`，导出类型和函数用 `PascalCase`，
  文件名用 `snake_case.go`。保留 `HTTP`、`ID` 等缩写，对改动的文件执行 `gofmt`。
- pre-v1 阶段移除接口时，在同一次变更中清理失效的代码路径、配置和测试夹具，
  避免仅为已移除的行为保留别名或重复配置键。记录[破坏性变更](git-conventions.md#提交与拉取请求)，
  保留仍受支持的平台和 Go 版本所需的实现与回归测试。

## Context、并发与资源归属

- 阻塞操作把 `ctx context.Context` 放在首个参数，向下传递取消信号和截止时间，重试与等待也要响应取消。
  已有请求上下文时沿用同一个上下文。例如 [`RequestOf.Data()`](../../../net/http/request_of.go)
  直接使用请求的 context 解码。
- 明确每个 goroutine 由谁启动、停止并等待退出，覆盖失败、取消和关闭路径。
  用 channel 或互斥锁保护共享状态，避免可变全局变量和在 `init` 中启动后台任务。
- 写清监听器、响应体、存储等由谁关闭。对切片、映射和池化缓冲区，说明调用方可持有多久。
  超过借用期限仍要使用的数据应先复制。所有返回路径都要释放本方持有的资源。

## 错误、日志与应用边界

- 出错尽早返回，补充失败操作的上下文。需要让调用方检查原因时用 `%w` 包装，
  通过 `errors.Is` 或 `errors.As` 判断。库内可恢复的输入或运行时错误应返回给调用方，避免 panic。
- 在能处理问题的层级记录一次日志。沿用包内的日志接口，提供必要的定位信息，避免记录凭据、请求体和令牌。
- 服务端与客户端共享的协议逻辑放在 [`net/http/wire`](../http-wire.md)，路由和重试策略分别由两端负责。
  成功响应的格式和业务表结构由应用决定。[SQL 工具](../sql.md)支持调用方自定义模型与迁移。
- [`HTTPError.Message`](../../../net/http/error_mapping.go) 属于公开信息，`ErrorResponseOf` 可能原样返回。
  禁止写入原始错误链、堆栈、SQL、内部路径或密钥。分别断言 HTTP 状态码和调用方收到的响应体。

## 依赖与平台

- 优先复用标准库、Keel 已有包和现有依赖。引入新库前说明现有方案的缺口，核对维护情况、许可证、
  安全性、传递依赖、最低 Go 版本和目标平台。离线时查阅本地源码、模块元数据和缓存文档，列明无法核实的部分。
- 遥测厂商 SDK 放在 [`otel/adapters/`](../../../otel/adapters/) 对应的独立模块中，保持根模块
  [`otel`](../telemetry.md) 契约独立。在依赖发生变化的模块执行 `go mod tidy`，
  审查 `go.mod` 和 `go.sum` 差异，再用 `go mod tidy -diff` 复核。
- 保持根模块在受支持的 `amd64`、`arm64` 目标上能以 `CGO_ENABLED=0` 交叉编译。
  运行竞态检测时需要在支持的宿主上启用 cgo。引入强制依赖 cgo 的库、架构限制或许可证例外前，先与维护者确认。
- 优先用 Go API 和系统调用，减少对外部命令的依赖。平台实现和测试放在对应文件中，用 `//go:build` 隔离。
  保留[支持平台](../platform-support.md)已有的后端。能力不可用时返回可判断的错误，
  例如 [`poller.NewEngine`](../../../net/poller/engine_unsupported.go) 返回 `poller.ErrNotSupported`。
- 新语法用版本标签隔离。HTTP 客户端在模块最低 Go 版本下提供[函数式 API](../../../net/http/client/generic.go)，
  在 `//go:build go1.27` 下额外提供[泛型方法](../../../net/http/client/generic_go127.go)。

## 测试

每个新增或改动的函数都要在同目录的 `*_test.go` 中有单元测试。相似输入适合表驱动。
修复缺陷时先复现，再断言调用方可观察的结果。单测应能在本地稳定复现。
需要真实设备、服务或特权的集成测试用 `integration` 标签隔离，跳过时说明原因。

| 行为 | 需要验证的内容 | 仓库示例 |
| --- | --- | --- |
| 配置选项 | 默认值、显式覆盖与合并顺序 | [配置测试](../../../config/config_test.go) |
| 惰性解码 | 共用请求上下文、副本只解码一次、失败结果缓存 | [请求测试](../../../net/http/request_of_test.go) |
| 并发关闭 | 唤醒、退出和关闭后的错误 | [Poller 测试](../../../net/poller/engine_lifecycle_test.go) |

交付前按[受影响的模块选择检查](../development.md#检查)。
