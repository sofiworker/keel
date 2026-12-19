# 平台支持

[English](../platform-support.md) | **简体中文** | [文档目录](README.md)

多数工具包使用跨平台 Go API。底层网络通过 build tag 选择实现；
能够编译不代表当前平台支持每个操作。

| 能力 | Linux | macOS / BSD | Windows |
| --- | --- | --- | --- |
| HTTP 与通用工具 | Go 实现 | Go 实现 | Go 实现 |
| TCP reactor 与 `Listen` | epoll | kqueue | Go netpoller（IOCP） |
| `poller.NewEngine` | epoll | kqueue | WSAPoll 套接字就绪通知 |
| `poller.NewCompletionEngine` | io_uring，需要内核支持 | 基于 kqueue 的读写 | 基于 WSAPoll 的套接字读写 |
| 地址及路由增删查 | netlink | 接口 ioctl、IPv6 ifconfig、路由套接字 | IP Helper |
| 速率、载波和双工 | ethtool | 接口 RIB 与媒体 ioctl | IP Helper、SetupAPI 与 NDIS |
| 连接表、网卡与协议计数 | procfs | 接口 RIB 和系统 netstat | IP Helper |
| 抓包、BPF 过滤与帧注入 | AF_PACKET | /dev/bpf | Npcap |
| pcap/pcapng 文件 | Go | Go | Go |
| TCP 流复制 | splice | OpenBSD 使用 SO_SPLICE，其余使用 Go 复制 | Go 复制 |
| 三层网关 | /dev/net/tun | macOS utun 或 BSD /dev/tunN | Wintun |

BSD 包括 FreeBSD、NetBSD、OpenBSD 和 DragonFly BSD。AIX 与 Solaris 的就绪和完成引擎使用 poll(2)。
Solaris 可使用 BPF 设备抓包和注入。其余平台的 TCP 监听、地址和链路枚举取决于标准库支持。硬件字段取决于驱动，未知速率为 -1 Mbps，
未知双工为 `DuplexUnknown`，缺少的字符串属性为空。自动协商标记为 false 也可能表示驱动未提供该属性。

修改地址及路由需要系统权限。BSD 的 IPv6 地址别名使用 `/sbin/ifconfig`，
连接表和协议计数使用系统自带的 `netstat`。Windows TUN 后端从程序目录或系统目录加载 `wintun.dll`。
具体子包见[网络说明](networking.md)，事件引擎见 [Poller](poller.md)。

## 抓包权限与 Npcap

Linux 原始套接字与 BSD BPF 设备需要相应权限或设备访问。
Windows 实时抓包需要可用的 Npcap 及其 DLL，打开失败时返回接口名与 Npcap 诊断。
单纯处理 pcap/pcapng 文件不需要抓包驱动。

## 测试与外部资源

Linux 实机/集成测试使用 `//go:build linux && integration`，需传入 `-tags=integration` 才会编译和运行：

- `net/netinfo/addr/addr_live_test.go`、`net/netinfo/link/link_live_test.go`、`net/netinfo/route/route_live_test.go`（netlink）
- `net/netinfo/ethtool/info_live_test.go`（ethtool ioctl）
- `net/netinfo/ipv6_proc_test.go`（`/proc/net/udp6`）
- `net/capture/live_integration_test.go`、`net/packet/craft/inject_integration_test.go`、`net/capture/rawcap/tpacket_live_test.go`（`CAP_NET_RAW` / root）

Linux 和 macOS 下的 `net/gateway` 集成测试 `TestTUNNativeClose` 打开临时 TUN 设备，需要相应设备权限。
Windows 和 BSD 下的 `TestLoopbackCaptureExpression` 通过本机 UDP 套接字检查抓包和过滤。两者都使用 `integration` 标签。

Windows 下可运行 `go test -tags=integration ./net/capture/rawcap -run TestNpcapLoopback -v`，
在两个本机 UDP 套接字之间验证过滤、抓包及回注。该测试需要 Npcap 回环设备访问权限。

其余测试默认编译，在缺少对应宿主能力时于运行时跳过：`net/capture` 中的 `tcpdump` 对照测试、
`net/poller` 中的 `io_uring` 测试、`net/packet/craft` 中的 `TestAFPacketInjectorSkip`、
以及 `net/capture/rawcap` 中 Windows Npcap DLL 测试
`TestOpenLiveNpcapError`。

可用 `go run ./scripts/checkskips` 解析 `go test -json` 输出并检查意外跳过的测试。
CI 在 Linux、macOS 和 Windows 上运行单测，使用 `-tags=integration` 交叉编译 13 个
`GOOS/GOARCH` 目标，在 Linux 和 macOS 上运行 `-race`，并在安装了 `tcpdump` 的特权 Linux
job 中执行集成测试。

OTLP 测试使用本地 HTTP/gRPC 接收端并覆盖 TLS；Prometheus 测试抓取本地 handler，
均不依赖外部 Collector。模块检查方式见[开发说明](development.md)。
