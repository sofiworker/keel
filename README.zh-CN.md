# Keel

<img align="right" src="docs/assets/mascot.svg" alt="Keel 吉祥物" width="180">

[English](README.md) | **简体中文**

面向应用开发的 Go 库集合，覆盖 HTTP、网络、缓存、配置、可观测性与 Agent。
Keel 意为船的「龙骨」；各包职责独立，可以按需组合。

[![CI](https://github.com/sofiworker/keel/actions/workflows/go.yml/badge.svg?branch=master&event=push)](https://github.com/sofiworker/keel/actions/workflows/go.yml)
[![codecov](https://codecov.io/gh/sofiworker/keel/branch/master/graph/badge.svg)](https://app.codecov.io/gh/sofiworker/keel)
[![Go Reference](https://pkg.go.dev/badge/github.com/sofiworker/keel.svg)](https://pkg.go.dev/github.com/sofiworker/keel)

> **开发中，pre-v1.0.0，禁止直接用于生产开发。**
> API 和存储格式可能发生不兼容变更，使用前请阅读[开发状态与使用限制](docs/zh-CN/development.md#开发状态)。

## 能力

| 领域 | 内容 | 文档 |
| --- | --- | --- |
| HTTP | 服务端、客户端、共享线格式、追踪与指标中间件 | [HTTP 服务端](docs/zh-CN/http.md)、[客户端](docs/zh-CN/http-client.md) |
| 网络 | TCP Reactor、BPF 抓包与注入、pcap/pcapng、分帧、多路复用、TUN 路由与端口转发 | [网络](docs/zh-CN/networking.md)、[平台支持](docs/zh-CN/platform-support.md) |
| 工具 | 缓存、配置、压缩、加解密、错误、日志、重试与反射 | [包使用指南](docs/zh-CN/README.md#包使用指南) |
| 基础设施 | DNS、服务发现、负载均衡与 SQL | [DNS](docs/zh-CN/dns.md)、[服务发现](docs/zh-CN/discovery.md)、[SQL](docs/zh-CN/sql.md) |
| 可观测性 | 后端无关的追踪与指标接口，4 个可选后端模块 | [可观测性](docs/zh-CN/telemetry.md) |
| Agent | 会话循环、模型请求、工具分发和请求历史准备 | [Agent 循环测试](agent/loop_test.go) |

## 安装

**网络包导入路径有破坏性变更。** HTTP、Poller 和 DNS 已移至 `net/` 下，原有网络子包按职责归组。
升级时请按[路径对照表](docs/zh-CN/migration.md#网络包导入路径)更新 import。

根模块要求 **Go 1.25.12+**；OTel、OTLP、OTel Prometheus 适配器要求 **Go 1.26.0+**。
通过 build tag 启用的 HTTP 泛型方法要求 Go 1.27+。

```sh
go get github.com/sofiworker/keel
```

可选后端模块当前通过本地 replace 联调，在其他项目中使用前请先阅读[安装说明](docs/zh-CN/installation.md)。

## 快速开始

按需导入包，与标准库并用时可以显式设置别名：

```go
import (
    stdhttp "net/http"

    cache "github.com/sofiworker/keel/cache"
    http "github.com/sofiworker/keel/net/http"
)
```

[使用说明](docs/zh-CN/usage.md)提供完整可运行的 HTTP 和内存缓存示例。
类型化 HTTP 路由通过 `RequestOf.Data()` 惰性解码请求体，并使用 handler 与请求共享的 context。详见[服务端指南](docs/zh-CN/http.md#请求上下文)。

每个 HTTP 服务器实例同时只允许一个 `Run` 或 `Serve` 调用，重复启动返回
`ErrServerRunning`。[服务端指南](docs/zh-CN/http.md)介绍了上传限制、SSE 写超时、响应完成回调和 OpenAPI 媒体类型。

从 `github.com/sofiworker/keel/net/gateway/forward` 导入 UDP 转发包，
调用 `forward.NewUDPBridge` 时传入本地 UDP 套接字和上游地址。
关闭桥接或本地套接字后，桥接会释放活动会话，`Start` 随之返回。

用模型 `Binding` 和显式 Prompt 创建 Agent，再调用
`a.Run(ctx, source, dispatch)`。输入源提供用户消息，Dispatch 接收已提交事件
和可选的流式增量。需要显式选择 Session 时使用 `NewSession` 或
`RunWithSession`。详见 [Agent SDK](docs/zh-CN/agent.md) 和
[Agent 示例](docs/zh-CN/agent-examples.md)。

## 文档

| 文档 | 内容 |
| --- | --- |
| [文档目录](docs/zh-CN/README.md) | 全部指南与包文档 |
| [安装说明](docs/zh-CN/installation.md) | 工具链、根模块与可选后端 |
| [使用说明](docs/zh-CN/usage.md) | 完整示例与生命周期约定 |
| [架构](docs/zh-CN/architecture.md) | 包职责与依赖边界 |
| [迁移指南](docs/zh-CN/migration.md) | 网络包路径、gk 及旧的 g 前缀导入路径迁移 |
| [平台支持](docs/zh-CN/platform-support.md) | 网络后端、权限、Npcap 和 Wintun |
| [开发说明](docs/zh-CN/development.md) | [项目开发约束](docs/zh-CN/development/README.md)、模块检查与文档约定 |
| [发布流程](docs/zh-CN/release.md) | 5 个模块的版本与发布顺序 |
| [变更记录](CHANGELOG.md) | 已记录的破坏性变更 |

英文文档位于 [docs](docs/README.md)。

## 参与开发

通过 [GitHub Issues](https://github.com/sofiworker/keel/issues) 和 Pull Request 提交问题或改进。
问题报告请包含包名、Go 版本、操作系统与最小复现。开发时遵循[Go 库开发规范](docs/zh-CN/development/backend-standards.md)，
提交前按改动范围执行[模块检查](docs/zh-CN/development.md#检查)，并遵循 [Git 约定](docs/zh-CN/development/git-conventions.md)。
