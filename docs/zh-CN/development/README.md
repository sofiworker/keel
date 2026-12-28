# Keel 项目开发约束

[English](../../development/README.md) | **简体中文** | [开发说明](../development.md) | [文档目录](../README.md)

[AGENTS.md](../../../AGENTS.md) 汇总仓库规则和 AI 代理的执行要求。设计与评审时按下表查找具体约束。
工具链和检查项以各模块的 `go.mod`、[Makefile](../../../Makefile)、
[lint 配置](../../../.golangci.yml)和 [CI 工作流](../../../.github/workflows/go.yml)为准。

## 按改动查找规则

| 改动 | 项目约束 | 对应规范 |
| --- | --- | --- |
| 新增 API 或配置项 | 组合小接口，可选配置优先用 `WithXxx`，写清默认值。 | [包与公开 API](backend-standards.md#包与公开-api) |
| 阻塞操作或启动 goroutine | 首个参数传入上下文，明确谁取消、等待和释放资源。 | [并发与资源归属](backend-standards.md#context并发与资源归属) |
| 返回错误 | 保留调用方需要判断的错误原因，HTTP 只对外展示安全信息。 | [错误与日志](backend-standards.md#错误日志与应用边界) |
| 引入依赖或系统调用 | 优先复用已有包，遥测 SDK 留在适配器模块，平台代码用构建标签隔离。 | [依赖与平台](backend-standards.md#依赖与平台) |
| 修改 Go 代码 | 格式化改动文件，每个改动函数都要有同目录测试，按 CI 配置运行 lint。 | [单元测试](backend-standards.md#测试) · [检查](../development.md#检查) |
| 修改遥测 | 根模块覆盖 HTTP 中间件和核心契约，受影响的后端模块要单独验证。 | [后端检查](../development.md#遥测后端) |
| 改变公开行为 | 同步测试、两份根 README 和相关指南，破坏性变更要记录影响和迁移步骤。 | [交付清单](../development.md#变更与发布) |
| 新增或移动文档 | 同步中英文目录，核对翻译、源码和许可证链接。 | [文档约定](../development.md#文档约定) |
| 准备提交或 PR | 聚焦一项可验证的改动，使用 Conventional Commits，说明取舍和验证结果。 | [Git 约定](git-conventions.md) |

## 上游参考资料

下面两份快照供查阅设计依据。上游给出其他可选方案时，遵循 Keel 已有的包布局、依赖约束和[检查要求](../development.md#检查)。

| 本地快照 | 建议查阅的场景 |
| --- | --- |
| [Uber Go Style Guide](../../development/uber-go-style-guide.md) | [错误处理](../../development/uber-go-style-guide.md#errors)、[表驱动测试](../../development/uber-go-style-guide.md#test-tables)、[函数式选项](../../development/uber-go-style-guide.md#functional-options) |
| [Standard Go Project Layout](../../development/golang-project-layout.md) | 调整目录前了解[包可见性与命令布局](../../development/golang-project-layout.md#go-directories) |

Project Layout 是社区建议，按需选用目录。Go 官方的 [Organizing a Go module](https://go.dev/doc/modules/layout)
可作为在线补充。快照中的翻译、图片和示例相对链接依赖上游仓库。

中英文共用同一份上游原文和 [Uber 许可证](../../development/uber-go-guide.LICENSE)。
[固定版本与来源](../../development/README.md#upstream-references)和
[SHA-256 校验命令](../../development/README.md#integrity-check)集中在英文页维护。
从 `docs/development/` 执行校验，三项都应显示 `OK`。
更新快照时保持上游原文不变，同步更新版本、来源、许可证信息和校验值。项目规则写入本地规范。
