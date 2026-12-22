# 迁移指南

[English](../migration.md) | **简体中文** | [文档目录](README.md)

## 网络包导入路径

**破坏性变更。** 按下表替换 `github.com/sofiworker/keel/` 之后的路径。
例如，Keel 的 HTTP 客户端使用 `github.com/sofiworker/keel/net/http/client`，
Go 标准库的 HTTP 包使用短路径 `"net/http"`。

| 原路径 | 当前路径 |
| --- | --- |
| `poller` | `net/poller` |
| `http` | `net/http` |
| `http/client` | `net/http/client` |
| `http/wire` | `net/http/wire` |
| `http/adapters/otel` | `net/http/adapters/otel` |
| `resolver` | `net/resolver` |
| `net/actor` | `net/stream/actor` |
| `net/codec` | `net/stream/codec` |
| `net/mux` | `net/stream/mux` |
| `net/forward` | `net/gateway/forward` |
| `net/pcap` | `net/capture/pcap` |
| `net/rawcap` | `net/capture/rawcap` |
| `net/layers` | `net/packet/layers` |
| `net/craft` | `net/packet/craft` |
| `net/replay` | `net/packet/replay` |
| `net/sniff` | `net/packet/sniff` |
| `net/addr` | `net/netinfo/addr` |
| `net/ethtool` | `net/netinfo/ethtool` |
| `net/link` | `net/netinfo/link` |
| `net/route` | `net/netinfo/route` |

同步更新脚本和 CI 中的包路径。在 Keel 仓库根目录执行 `go test ./net/...`
即可检查全部网络包。各包职责见[网络指南](networking.md)。

## 仓库与导入路径

仓库 module 为 `github.com/sofiworker/keel`。当前顶层包路径和 package 标识符如下。
除非调用方显式设置 import alias，Go 代码中的选择器默认使用声明的 package 名称。

| 包 | 导入路径 | package 声明 |
| --- | --- | --- |
| `agent` | `agent` | `agent` |
| `cache` | `cache` | `cache` |
| `compress` | `compress` | `compress` |
| `config` | `config` | `config` |
| `crypt` | `crypt` | `crypt` |
| `err` | `err` | `err` |
| `log` | `log` | `log` |
| `net` | `net` | `net` |
| `net/http` | `net/http` | `http` |
| `net/http/client` | `net/http/client` | `client` |
| `net/http/adapters/otel` | `net/http/adapters/otel` | `httpotel` |
| `net/poller` | `net/poller` | `poller` |
| `otel` | `otel` | `otel` |
| `retry` | `retry` | `retry` |
| `rx` | `rx` | `rx` |
| `sd` | `sd` | `sd` |
| `sql` | `sql` | `sql` |

只有在需要澄清与标准库或其他依赖的同名冲突时才使用显式 alias：

```go
import (
    stdhttp "net/http"
    keelhttp "github.com/sofiworker/keel/net/http"
)
```

## 遥测 scope

托管 OTel 适配器当前默认 scope 名仍为 `github.com/sofiworker/keel/otel`；
目录改名不会自动修改这个运行时字符串。仪表盘或查询依赖 scope 时，
通过 `WithInstrumentationName` 显式配置需要的名称。

## 文档路径

根目录 `README.md` 为英文，中文为 `README.zh-CN.md`。
详细英文文档集中在 `docs/`，中文位于 `docs/zh-CN/`，两种语言使用相同文件名。
原来的包内 README 与 `README.en.md` 已集中迁入文档目录，从[目录页](README.md)进入。
