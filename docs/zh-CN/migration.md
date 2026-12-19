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
| `http/adapters/gotel` | `net/http/adapters/gotel` |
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

仓库已更名为 `github.com/sofiworker/keel`。先替换旧的
`github.com/sofiworker/gk` 前缀，再更新包路径的第一段：

| 原路径 | 当前路径 | 原路径 | 当前路径 |
| --- | --- | --- | --- |
| `gai` | `agent` | `gcache` | `cache` |
| `gcompress` | `compress` | `gconfig` | `config` |
| `gcrypt` | `crypt` | `ghttp` | `net/http` |
| `glog` | `log` | `gnet` | `net` |
| `gotel` | `otel` | `gpoller` | `net/poller` |
| `gresolver` | `net/resolver` | `gretry` | `retry` |
| `grx` | `rx` | `gsd` | `sd` |
| `gsql` | `sql` | `gerr` | `gerr`（保留） |

迁移 `gnet` 子包时，先将 `gnet` 改为 `net`，再按[网络包导入路径](#网络包导入路径)更新子目录。
例如 `gnet/pcap` 的新路径为 `net/capture/pcap`。独立遥测后端模块位于 `otel/adapters/*`。

同步更新 import、应用的 `require`/`replace`、脚本及 CI 工作目录，
再运行 `go mod tidy` 和应用测试。4 个后端模块也需要分别检查。

## 包标识符

部分新目录仍保留旧的 package 声明。Go 默认导入标识符取自 package 声明，不取自目录名：

| 目录 | 当前 package | 建议显式别名 |
| --- | --- | --- |
| `cache` | `gcache` | `cache` |
| `net/http` | `ghttp` | `keelhttp` |
| `log` | `glog` | `keellog` |
| `net` | `gnet` | `keelnet` |
| `otel` | `gotel` | `telemetry` |
| `retry` | `gretry` | `retry` |
| `net/http/adapters/gotel` | `ghttpotel` | `httpotel` |

详细包指南中的片段可能使用这些 package 标识符。显式别名既适配当前声明，也能避开标准库
或厂商 SDK 的同名包：

```go
import (
    stdhttp "net/http"
    keelhttp "github.com/sofiworker/keel/net/http"
)
```

## 遥测 scope

托管 OTel 适配器当前默认 scope 名仍为 `github.com/sofiworker/keel/gotel`；
目录改名不会自动修改这个运行时字符串。仪表盘或查询依赖 scope 时，
通过 `WithInstrumentationName` 显式配置需要的名称。

## 文档路径

根目录 `README.md` 为英文，中文为 `README.zh-CN.md`。
详细英文文档集中在 `docs/`，中文位于 `docs/zh-CN/`，两种语言使用相同文件名。
原来的包内 README 与 `README.en.md` 已集中迁入文档目录，从[目录页](README.md)进入。
