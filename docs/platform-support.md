# Platform support

**English** | [简体中文](zh-CN/platform-support.md) | [Documentation](README.md)

Most utilities use portable Go APIs. Low-level networking selects implementations with
build tags. Compilation alone does not establish availability of every operation.

| Capability | Linux | macOS / BSD | Windows |
| --- | --- | --- | --- |
| HTTP and portable utilities | Go implementations | Go implementations | Go implementations |
| TCP reactor and `Listen` | epoll | kqueue | Go netpoller (IOCP) |
| `poller.NewEngine` | epoll | kqueue | WSAPoll for sockets |
| `poller.NewCompletionEngine` | io_uring, kernel support required | kqueue-backed I/O | WSAPoll-backed socket I/O |
| Address and route list/add/delete | netlink | interface ioctls, IPv6 ifconfig, routing socket | IP Helper |
| Link speed, carrier and duplex | ethtool | interface RIB and media ioctl | IP Helper, SetupAPI and NDIS |
| Connections, interface and protocol counters | procfs | interface RIB and system netstat | IP Helper |
| Capture, BPF and frame injection | AF_PACKET | /dev/bpf | Npcap |
| pcap/pcapng files | Go | Go | Go |
| TCP stream copy | splice | OpenBSD SO_SPLICE, Go copy elsewhere | Go copy |
| L3 gateway | /dev/net/tun | macOS utun or BSD /dev/tunN | Wintun |

BSD covers FreeBSD, NetBSD, OpenBSD and DragonFly BSD. AIX and Solaris use poll(2)
for readiness and completion. Solaris can use BPF devices for capture and injection.
Go's TCP listener, address listing and link enumeration
are also available on other targets with the corresponding standard library support.
Hardware fields depend on driver support. Unknown speed is -1 Mbps, unknown duplex
is `DuplexUnknown` and unavailable string properties are empty. A false negotiation
flag can also mean the driver did not report its configuration.

Address and route changes require host privileges. The BSD IPv6 alias path uses
`/sbin/ifconfig`. Connection and protocol snapshots require system `netstat`.
The Windows TUN backend loads `wintun.dll` from the application or system directory.
See [Networking](networking.md) and [Poller](poller.md).

## Capture privileges and Npcap

Linux raw sockets and BSD BPF devices require the appropriate privileges or device access.
Windows live capture requires a working Npcap installation and DLLs. On open failure,
the adapter returns the interface name and Npcap diagnostic.
File-based pcap/pcapng processing does not require a capture driver.

## Tests and external resources

Linux live/integration tests use `//go:build linux && integration` and require
`-tags=integration` to compile and run:

- `net/netinfo/addr/addr_live_test.go`, `net/netinfo/link/link_live_test.go`, `net/netinfo/route/route_live_test.go` (netlink)
- `net/netinfo/ethtool/info_live_test.go` (ethtool ioctl)
- `net/netinfo/ipv6_proc_test.go` (`/proc/net/udp6`)
- `net/capture/live_integration_test.go`, `net/packet/craft/inject_integration_test.go`, `net/capture/rawcap/tpacket_live_test.go` (`CAP_NET_RAW` / root)

On Linux and macOS, `TestTUNNativeClose` in `net/gateway` uses the `integration` tag
and opens a temporary unconfigured TUN device with the host's device permissions.
On Windows and BSD, `TestLoopbackCaptureExpression` exercises the capture API
with local UDP sockets under the same tag.

On Windows, `go test -tags=integration ./net/capture/rawcap -run TestNpcapLoopback -v`
checks filtered capture and reinjection between two loopback UDP sockets. It requires
Npcap with loopback access.

Other tests compile by default and skip at runtime when their host capability is absent:
`tcpdump` comparison tests in `net/capture`, `io_uring` tests in `net/poller`,
`TestAFPacketInjectorSkip` in `net/packet/craft`,
and `TestOpenLiveNpcapError` in `net/capture/rawcap` (Windows Npcap DLL).

Use `go run ./scripts/checkskips` on `go test -json` output to inspect or enforce
skipped tests. CI runs unit tests on Linux, macOS and Windows, cross-compiles 13
`GOOS/GOARCH` targets with `-tags=integration`, runs `-race` on Linux and macOS,
and executes privileged Linux integration tests with `tcpdump` installed.

OTLP tests run local HTTP/gRPC receivers, including TLS. Prometheus tests scrape local handlers.
They do not require an external collector. See [Development](development.md) for module checks.
