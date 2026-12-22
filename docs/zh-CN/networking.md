# 网络

[English](../networking.md) | **简体中文** | [文档目录](README.md)

[源码](../../net/) · `github.com/sofiworker/keel/net`

网络相关代码集中在 `net/` 下。按需导入具体包，路径前缀为 `github.com/sofiworker/keel/`。
例如，Keel HTTP 服务端的完整路径是 `github.com/sofiworker/keel/net/http`，
标准库 HTTP 包的导入路径是 `net/http`。升级旧代码时见[导入路径对照表](migration.md#网络包导入路径)。

## 包目录

| 相对路径 | 用途 |
| --- | --- |
| [`net`](../../net/) | TCP reactor、协议识别和兼容标准库的监听器，包名为 `net` |
| [`net/poller`](poller.md) | 就绪与完成引擎、环形缓冲和时间轮 |
| [`net/http`](http.md) | HTTP 服务端、路由和中间件，包名为 `http` |
| [`net/http/client`](http-client.md) | HTTP 请求、重试和流式响应 |
| [`net/http/wire`](http-wire.md) | 两端共用的解码、媒体类型、SSE 和状态码 |
| [`net/http/adapters/otel`](http-telemetry.md) | HTTP 追踪和指标中间件 |
| [`net/resolver`](dns.md) | DNS 解析器和 resolv.conf 配置解析 |
| [`net/stream/actor`](../../net/stream/actor/) | 每条连接由一个 Worker 持有，通过邮箱串行处理消息 |
| [`net/stream/codec`](../../net/stream/codec/) | 长度字段、分隔符、按行、定长和 HTTP 分帧器 |
| [`net/stream/mux`](../../net/stream/mux/) | 兼容 yamux 的多路复用、逐流窗口、FIN 半关闭和 Ping 保活 |
| [`net/gateway`](../../net/gateway/) | IPv4/IPv6 TUN 路由、TCP/UDP 端口转发和协议钩子 |
| [`net/gateway/forward`](../../net/gateway/forward/) | 独立的 TCP 和 UDP 转发桥、半关闭和 splice |
| [`net/capture`](../../net/capture/) | 实时抓包、经典 BPF 过滤和文件记录 |
| [`net/capture/rawcap`](../../net/capture/rawcap/) | 通过 AF_PACKET、BSD BPF 或 Npcap 收发原始报文 |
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

## 抓包、主机网络和网关

### 实时抓包与注入

每次抓包选择一种过滤器来源。`WithExpr` 按以太网或 DLT_NULL 回环格式编译表达式，`WithFilterInstructions` 接收经典 BPF 指令，
`WithFilterRaw` 接收按大端序编码的 8 字节指令。Linux、BSD 和 Windows 分别通过
SO_ATTACH_FILTER、BIOCSETF、pcap_setfilter 安装过滤器。安装失败时 `capture.New` 返回错误，
可用 `errors.Is` 判断后端是否返回 `rawcap.ErrFilterNotSupported`。

`rawcap.OpenLive` 和 `craft.NewAFPacketInjector` 接收 Go 网卡名。Windows 也接受原生 Npcap 设备路径，
打开失败时返回接口名和 Npcap 诊断。请按设备的链路格式传入数据，Windows 回环设备采用 DLT_NULL。
使用完注入器后，通过 `io.Closer` 释放设备。DLT_NULL 的文件链路类型为零。
pcap 和 pcapng 会保留因 snaplen 截断的报文原始长度。

### 网卡与路由管理

`addr.List("")` 列出所有地址，Windows 可传网卡 GUID 或友好名称。添加地址时，
将主机 IP 写入 `Address.IPNet.IP`，将前缀掩码写入 `Address.IPNet.Mask`，
并用名称或索引指定网卡。`route.List(0)`、`route.List(4)`、`route.List(6)`
分别列出全部路由、IPv4 路由和 IPv6 路由。Windows 和 BSD 中只指定网关代表默认路由。
直连路由和链路本地网关需要指定接口。平台不支持的路由属性可用 `errors.Is(err, route.ErrNotSupported)` 判断。

`netinfo.Connections` 列出 TCP 和 UDP 端点。Windows 的 UDP 表提供本地端点，Linux 还提供 UID 和 inode。
`ProtoCounters` 使用 `Tcp.ActiveOpens` 等键名，可用项取决于操作系统。Windows 的 IPv6 计数使用
`Ip6`、`Tcp6`、`Udp6`、`Icmp6` 前缀。

### TUN 三层路由

`gateway.OpenTUN(ctx, name)` 打开 Linux tun 接口、macOS `utunN`、BSD `tunN` 或指定名称的 Wintun 适配器。
Linux 和 macOS 允许传空字符串自动选名，Windows 在适配器缺失时创建它。接口地址和主机路由需单独配置。
也可以传入自定义 `gateway.TUN`，每次读写一个完整 IP 数据报，关闭时应唤醒阻塞的读写操作。

```go
func runRouter(ctx context.Context, left, right gateway.TUN) error {
    g := gateway.New(nil,
        gateway.WithTUN(left, netip.MustParsePrefix("192.0.2.0/24"),
            netip.MustParsePrefix("2001:db8:1::/64")),
        gateway.WithTUN(right, netip.MustParsePrefix("198.51.100.0/24"),
            netip.MustParsePrefix("2001:db8:2::/64")),
    )
    return g.Run(ctx)
}
```

`Run` 接管设备，在启动失败、上下文取消或调用 `Stop` 时关闭它们。至少注册两个名称不同的设备，
各目的前缀应唯一。网关按最长前缀匹配转发，递减 TTL 或 Hop Limit 并更新 IPv4 头校验和。
格式错误、跳数耗尽、无匹配路由或出入设备相同的包会被丢弃。每个网关运行一次，
可同时配置 TCP/UDP 端口转发和 TUN 路由。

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

**迁移说明（破坏性变更）：** 原 `net/pcapng` 包已移除。将导入路径改为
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

    net "github.com/sofiworker/keel/net"
)

type echo struct{}

func (echo) OnBoot(_ *net.Server) error { return nil }
func (echo) OnOpen(c net.Conn) ([]byte, net.Action) {
    return nil, net.ActionNone
}
func (echo) OnTraffic(c net.Conn) net.Action {
    buf := make([]byte, 4096)
    n, err := c.Read(buf)
    if err != nil {
        return net.ActionClose
    }
    if _, err := c.Write(buf[:n]); err != nil {
        return net.ActionClose
    }
    return net.ActionNone
}
func (echo) OnClose(net.Conn, error)                       {}
func (echo) OnTick() (time.Duration, net.Action)           { return time.Second, net.ActionNone }

func main() {
    s := net.New(echo{})
    _ = s.Serve(":9000")
}
```

可运行示例见[服务端测试](../../net/server_test.go)和[回声基准测试](../../net/echo_bench_test.go)。

## 引擎切换

```go
// 指定就绪引擎，Windows reactor 通过 Wake 分派回调。
s := net.New(h, net.WithEngine(eng))

// 使用内置 epoll 或 kqueue 的服务器可选择忙轮询。
busy := net.New(h, net.WithPollInterval(0))
```


## 通过 Listen 提供 HTTP 服务

`net.Listen` 返回标准库的 `net.Listener`，可以交给 `http.Server.Serve` 或 Keel 的
`http.Server.ServeContext`。需要指定事件引擎时，将 `net.WithEngine(engine)` 传给 `net.Listen`。
[HTTP 往返测试](../../net/http_test.go)演示了如何在本机回环上组合 `net/poller`、Keel 服务端与客户端。

```go
// 通过平台 reactor 提供标准库兼容的 net.Listener。
ln, err := net.Listen(":8080")
if err != nil {
    log.Fatal(err)
}
defer ln.Close()
httpSrv := &http.Server{Handler: echoHandler}
_ = httpSrv.Serve(ln) // net/http 直接消费
```

关闭 listener 会停止接收新连接并释放仍在 `Accept` 队列中的连接。已经由
`Accept` 返回的连接仍可使用；这些连接全部关闭后 reactor 才会退出。

## 基准

`go test -bench 'Echo' ./net/` 对比 net reactor 与标准库 net 的回显往返。
注意：虚拟化环境下内核线程唤醒可达数十 µs，会放大阻塞引擎的往返延迟
（引擎自身唤醒路径约 2.5µs，见 `WithPollInterval(0)` 模式）；真实硬件上
为 µs 级。吞吐型场景建议用多连接并发基准。

## 使用示例（layers）

```go
import "github.com/sofiworker/keel/net/packet/layers"
```
