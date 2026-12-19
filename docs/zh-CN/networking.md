# 网络

[English](../networking.md) | **简体中文** | [文档目录](README.md)

[源码](../../net/) · `github.com/sofiworker/keel/net`

网络相关代码集中在 `net/` 下。按需导入具体包，路径前缀为 `github.com/sofiworker/keel/`。
例如，Keel HTTP 服务端的完整路径是 `github.com/sofiworker/keel/net/http`，
标准库 HTTP 包的导入路径是 `net/http`。升级旧代码时见[导入路径对照表](migration.md#网络包导入路径)。

## 包目录

| 相对路径 | 用途 |
| --- | --- |
| [`net`](../../net/) | TCP reactor、协议识别和兼容标准库的监听器，包名为 `gnet` |
| [`net/poller`](poller.md) | 就绪与完成引擎、环形缓冲和时间轮 |
| [`net/http`](http.md) | HTTP 服务端、路由和中间件，包名为 `ghttp` |
| [`net/http/client`](http-client.md) | HTTP 请求、重试和流式响应 |
| [`net/http/wire`](http-wire.md) | 两端共用的解码、媒体类型、SSE 和状态码 |
| [`net/http/adapters/gotel`](http-telemetry.md) | HTTP 追踪和指标中间件 |
| [`net/resolver`](dns.md) | DNS 解析器和 resolv.conf 配置解析 |
| [`net/stream/actor`](../../net/stream/actor/) | 每条连接由一个 Worker 持有，通过邮箱串行处理消息 |
| [`net/stream/codec`](../../net/stream/codec/) | 长度字段、分隔符、按行、定长和 HTTP 分帧器 |
| [`net/stream/mux`](../../net/stream/mux/) | 兼容 yamux 的多路复用、逐流窗口、FIN 半关闭和 Ping 保活 |
| [`net/gateway`](../../net/gateway/) | TCP/UDP 端口转发、规则路由和协议钩子 |
| [`net/gateway/forward`](../../net/gateway/forward/) | 独立的 TCP 和 UDP 转发桥、半关闭和 splice |
| [`net/capture`](../../net/capture/) | 实时抓包、经典 BPF 过滤和文件记录 |
| [`net/capture/rawcap`](../../net/capture/rawcap/) | 通过 AF_PACKET、BSD BPF 或 Npcap 抓取原始报文 |
| [`net/capture/pcap`](../../net/capture/pcap/) | 自动识别、读写和过滤 pcap 与 pcapng 文件 |
| [`net/packet`](../../net/packet/) | 统一报文表示、解析缓存以及网络层和传输层访问 |
| [`net/packet/layers`](../../net/packet/layers/) | 以太网、ARP、IPv4/IPv6、TCP、UDP、ICMP、DNS 编解码和校验和 |
| [`net/packet/craft`](../../net/packet/craft/) | 报文构造，通过设备或 `net.Conn` 注入 |
| [`net/packet/sniff`](../../net/packet/sniff/) | 五元组流跟踪、TCP 重组和分析 |
| [`net/packet/replay`](../../net/packet/replay/) | 按时间戳、包速率或倍速回放，支持循环和 IP/MAC 重写 |
| [`net/netinfo`](../../net/netinfo/) | 主机网卡汇总、连接表和流量统计 |
| [`net/netinfo/addr`](../../net/netinfo/addr/) | 查询、添加和删除网卡地址 |
| [`net/netinfo/link`](../../net/netinfo/link/) | 网卡和链路状态 |
| [`net/netinfo/ethtool`](../../net/netinfo/ethtool/) | 驱动、速率和链路协商信息 |
| [`net/netinfo/route`](../../net/netinfo/route/) | 查询、添加和删除主机路由 |

`net/stream/` 是分组目录，使用时导入其中的具体子包。操作系统后端、权限和集成测试见[平台支持](platform-support.md)。

Windows 下 `rawcap.OpenLive` 打开失败时返回包含接口名和 Npcap 诊断信息的错误。

## 抓包文件统一入口

所有抓包文件格式都封装在 `github.com/sofiworker/keel/net/capture/pcap` 内。
`NewReader(io.Reader)` 根据文件头自动识别 classic pcap（微秒/纳秒、大小端）和
pcapng，不要求输入支持 seek；两种格式都返回同一个 `Packet` 类型。
`NewWriter` 默认输出 classic pcap，通过 `WithFormat(pcap.FormatPCAPNG)` 选择 pcapng。

```go
reader, err := pcap.NewReader(input)
if err != nil {
    return err
}
pkt, err := reader.ReadPacket()
if err != nil {
    return err
}

writer, err := pcap.NewWriter(output, pcap.WithFormat(pcap.FormatPCAPNG))
if err != nil {
    return err
}
defer writer.Close()
return writer.WritePacketData(pkt.Data, pkt.Timestamp)
```

上例将报文字节写入默认接口；需要保留原始长度、接口编号或选项时，使用
`WritePacket(*pcap.Packet)`。`Packet` 包含 `InterfaceID`、`LinkType`、
`CapturedLen`、`OriginalLen`、`Options` 和原有的 classic `Header`。
pcapng 可通过 `AddInterface` 注册多个接口（编号从零开始）；未注册接口时首次向
接口零写入会使用 `WithLinkType`、`WithSnapLen`、`WithTimestampResolution` 自动注册。
classic pcap 仅支持接口零。

`InterfaceInfo` 查询已读取的接口信息；pcapng 接口编号在每个 Section 内独立编号。
`NextBlock`、`CurrentSection`、块类型和 Section/接口选项均位于 `pcap` 包。
classic pcap 调用 `NextBlock` 返回 `ErrUnsupportedFormat`；`Header` 对 pcapng 返回零值，
应改用 `CurrentSection` 和 `InterfaceInfo` 查询元数据。
`FilterCopy` 自动识别并保持输入格式，保留 pcapng 的 Section、接口、报文选项和未知块。
Reader 不关闭输入；Writer 的 `Close` 会刷新缓冲并关闭底层 `io.Closer`，
`FilterCopy` 也会关闭支持 `io.Closer` 的输出。并发写入需要调用方同步。
后续增加格式时，其编解码实现和格式分派也放在该包内，上层共用读写和报文接口。

**迁移说明（破坏性变更）：** 原 `gnet/pcapng` 包已移除。将导入路径改为
`github.com/sofiworker/keel/net/capture/pcap`，`NewReader` 现在返回 `(*Reader, error)`；创建 pcapng Writer 时增加
`WithFormat(FormatPCAPNG)`，将 `WritePacket(id, data, ts, opts...)` 改为
`WritePacket(&pcap.Packet{InterfaceID: id, Data: data, Timestamp: ts, Options: opts})`。
原 pcapng 的块、错误、Section 和接口配置名称保持不变，统一使用 `pcap` 前缀。
`AddInterface` 的 link type 参数统一为 `uint32`（pcapng 值仍须在 `uint16` 范围内）。
`capture.Format` 及其常量转为统一格式类型的别名；`packet.FromPCAP` 和
`sniff.NewPcapSource` 均支持两种格式，原 `FromPCAPNG`、`NewPcapngSource` 保留为别名入口。

## 根包使用示例（reactor echo）

```go
package main

import (
    "time"

    gnet "github.com/sofiworker/keel/net"
)

type echo struct{}

func (echo) OnBoot(_ *gnet.Server) error { return nil }
func (echo) OnOpen(c gnet.Conn) ([]byte, gnet.Action) {
    return nil, gnet.ActionNone
}
func (echo) OnTraffic(c gnet.Conn) gnet.Action {
    buf := make([]byte, 4096)
    n, err := c.Read(buf)
    if err != nil {
        return gnet.ActionClose
    }
    if _, err := c.Write(buf[:n]); err != nil {
        return gnet.ActionClose
    }
    return gnet.ActionNone
}
func (echo) OnClose(gnet.Conn, error)                       {}
func (echo) OnTick() (time.Duration, gnet.Action)           { return time.Second, gnet.ActionNone }

func main() {
    s := gnet.New(echo{})
    _ = s.Serve(":9000")
}
```

可运行示例见[服务端测试](../../net/server_test.go)和[回声基准测试](../../net/echo_bench_test.go)。

## 引擎切换

```go
// 指定就绪引擎。
s := gnet.New(h, gnet.WithEngine(eng))

// 使用内置 epoll 或 kqueue 的服务器可选择忙轮询。
busy := gnet.New(h, gnet.WithPollInterval(0))
```


## 通过 Listen 提供 HTTP 服务

`gnet.Listen` 返回标准库的 `net.Listener`，可以交给 `http.Server.Serve` 或 Keel 的
`ghttp.Server.ServeContext`。需要指定事件引擎时，将 `gnet.WithEngine(engine)` 传给 `gnet.Listen`。
[HTTP 往返测试](../../net/http_test.go)演示了如何在本机回环上组合 `net/poller`、Keel 服务端与客户端。

```go
// 通过平台 reactor 提供标准库兼容的 net.Listener。
ln, err := gnet.Listen(":8080")
if err != nil {
    log.Fatal(err)
}
defer ln.Close()
httpSrv := &http.Server{Handler: echoHandler}
_ = httpSrv.Serve(ln) // net/http 直接消费
```

## 基准

`go test -bench 'Echo' ./net/` 对比 gnet reactor 与标准库 net 的回显往返。
注意：虚拟化环境下内核线程唤醒可达数十 µs，会放大阻塞引擎的往返延迟
（引擎自身唤醒路径约 2.5µs，见 `WithPollInterval(0)` 模式）；真实硬件上
为 µs 级。吞吐型场景建议用多连接并发基准。

## 使用示例（layers）

```go
import "github.com/sofiworker/keel/net/packet/layers"
```
