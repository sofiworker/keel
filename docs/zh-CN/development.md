# 开发说明

[English](../development.md) | **简体中文** | [文档目录](README.md)

[项目开发约束](development/README.md) · [Go 库开发规范](development/backend-standards.md) · [检查](#检查) · [Git 约定](development/git-conventions.md) · [AGENTS.md](../../AGENTS.md)

## 开发状态

**整个仓库处于开发中（pre-v1.0.0），禁止直接用于生产开发。**
本说明优先于各主题文档中的功能描述。API、默认值和存储格式可能发生不兼容变更，
当前实现尚未完成生产环境规模、安全与兼容性验证。

仅允许用于内部实验、原型、学习与开发联调。如需用于其他场景，先与维护者确认版本、
稳定性和迁移路径，或等待 v1.0.0 正式发布。远程推送、打 tag、发布和部署分别需要维护者明确授权。

## 仓库结构

Keel 由可独立使用的 Go 包组成。先确定改动属于哪个包和模块，再选择验证范围。以下路径相对仓库根目录。

| 路径 | 职责 |
| --- | --- |
| `agent/` | 模型与工具执行、会话、上下文和 Sandbox |
| `cache/`、`config/`、`log/`、`compress/`、`crypt/`、`err/` | 应用工具、数据处理与错误 |
| `net/`、`net/poller/`、`net/resolver/` | Reactor、连接流、网关、报文、抓包、主机网络、事件引擎与 DNS |
| `net/http/`、`net/http/client/`、`net/http/wire/` | HTTP 服务端、客户端和共享协议原语 |
| `otel/`、`net/http/adapters/otel/` | 根模块内的遥测接口与 HTTP 中间件 |
| `otel/adapters/*/` | 4 个独立的遥测后端模块，各自管理依赖 |
| `retry/`、`rx/`、`sd/`、`sql/` | 重试、反射、服务发现与数据库工具 |

[根模块](../../go.mod)和原生 Prometheus 适配器要求 Go 1.25.12+。
OTel、OTLP、OTel Prometheus 适配器要求 Go 1.26.0+。
HTTP 客户端通过构建标签启用的泛型方法，以及全仓库的 `gofmt` 检查，需要 Go 1.27+。
详见[安装说明](installation.md)与[架构](architecture.md)。

## 检查

### 开发过程中

优先运行与改动相关的测试。例如修改 HTTP 请求体的惰性解码逻辑，可以先运行回归用例，再对所在包做竞态检测。

```sh
go test ./net/http -run '^TestRequestOfCopiesShareDecoder$'
go test -race ./net/http
```

除非另有说明，命令从仓库根目录执行。AI 代理按离线环境工作，使用本地工具和模块缓存。
缺少依赖或检查被跳过时，说明具体原因。

### 根模块

按 [AGENTS.md](../../AGENTS.md) 的要求，AI 代理交付前执行以下两条命令。

```sh
make check
go test ./...
```

`make check` 依次执行 `go fmt`、`go vet`、`go test`，可能改写 Go 文件，运行前先检查工作区。
只读检查格式用 `make fmt-check`，单独运行 vet 和测试用 `make ci`。
`make check` 和 `make ci` 均不含 lint。

| 改动 | 补充检查 |
| --- | --- |
| 文档 | 运行 `git diff --check`。核对链接、标题锚点、翻译与示例命令，也要检查新增文件。 |
| Go 代码 | `golangci-lint run --build-tags=integration ./...` 与根模块 CI 的标签一致。`make lint` 使用默认标签。 |
| 模块依赖 | 在发生变化的模块执行 `go mod tidy`，审查差异后用 `go mod tidy -diff` 复核。 |
| 并发状态或生命周期 | 对受影响的包运行 `go test -race`。根模块全量竞态检测用 `make test-race`。 |
| 平台代码或构建标签 | `make check-cross` 对 13 个目标执行带 `integration` 标签的 vet 和测试编译，不会在目标系统上运行测试。 |
| 真实网络或设备访问 | 先核对[平台条件](platform-support.md)，再执行 `make test-integration` 并查看 [checkskips](../../scripts/checkskips/) 汇总的跳过项。 |

### 遥测后端

**根目录的 `go test ./...` 不会进入嵌套模块。** 修改适配器时检查该模块及依赖它的模块。
变更共享的 `otel` 契约可能影响全部 4 个后端。以下 POSIX 脚本检查所有后端，
也可以进入单个适配器目录执行其中的 4 条检查命令。竞态检测需要在支持的宿主上启用 cgo。

```sh
for adapter in otel prometheus otlp otelprometheus; do
    (
        cd "otel/adapters/$adapter" &&
        go mod tidy -diff &&
        go vet ./... &&
        go test -race ./... &&
        golangci-lint run ./...
    ) || exit 1
done
```

`make check-adapters` 在 4 个模块中执行格式化、vet 和普通测试。
`make check-matrix` 通过 [Shell 脚本](../../scripts/test_matrix.sh)检查根模块、适配器和交叉编译。
Windows 可用 [test_matrix.ps1](../../scripts/test_matrix.ps1)，该脚本的适配器测试不带 `-race`，
交叉编译阶段在 vet 后执行 `go build`。
目标、工具版本和覆盖率任务详见 [Makefile](../../Makefile)、[lint 配置](../../.golangci.yml)
和 [CI 工作流](../../.github/workflows/go.yml)。

## 文档约定

- [README.md](../../README.md) 是英文项目入口，[README.zh-CN.md](../../README.zh-CN.md) 是中文项目入口。
  英文指南放在 `docs/`，中文用 `docs/zh-CN/` 下的同名文件，避免在源码目录重复维护详细指南。
- 每个主题都链接到另一语言版本与本语言目录，新增主题同步加入两份目录。
  移动页面时检查指向源码、许可证和标题锚点的相对链接。
- 对照实现核实示例、默认值、Go 版本与包名。注意区分导入路径和 [package 标识符](migration.md#包标识符)。

## 变更与发布

- [ ] 每个新增或改动的函数都有相邻的单元测试。列明执行的检查、结果及跳过原因。
- [ ] 公开行为、API 或命令行参数变化时，更新两份根 README 和受影响的中英文指南。
- [ ] 破坏性变更在提交说明和两份 README 中显式标注，并在[变更记录](../../CHANGELOG.md)和[迁移指南](migration.md)中说明影响与替代用法。
- [ ] 按 [Git 约定](development/git-conventions.md)控制提交范围、使用 Conventional Commits，并在 PR 说明理由与取舍。获授权后按[发布流程](release.md)操作。
