# Networking

**English** | [简体中文](zh-CN/networking.md) | [Documentation](README.md)

[Source](../net/) · `github.com/sofiworker/keel/net`

Import individual packages under `github.com/sofiworker/keel/`. For example,
`github.com/sofiworker/keel/net/http` provides the Keel HTTP server and `net/http`
refers to the Go standard library. For upgrades, see the [import mapping](migration.md#network-imports).

## Package map

| Relative path | Purpose |
| --- | --- |
| [`net`](../net/) | TCP reactor, protocol detection and a standard-library-compatible listener (package `net`) |
| [`net/poller`](poller.md) | Readiness and completion engines, ring buffer and timing wheel |
| [`net/http`](http.md) | HTTP server, routing and middleware (package `http`) |
| [`net/http/client`](http-client.md) | HTTP requests, retries and streaming responses |
| [`net/http/wire`](http-wire.md) | Shared decoding, media types, SSE and status codes |
| [`net/http/adapters/otel`](http-telemetry.md) | HTTP tracing and metrics middleware |
| [`net/resolver`](dns.md) | DNS resolvers and resolv.conf parsing |
| [`net/stream/actor`](../net/stream/actor/) | One worker per connection with a serial mailbox |
| [`net/stream/codec`](../net/stream/codec/) | Length-field, delimiter, line, fixed-length and HTTP framers |
| [`net/stream/mux`](../net/stream/mux/) | Yamux-compatible streams, per-stream flow control, FIN and ping |
| [`net/gateway`](../net/gateway/) | IPv4/IPv6 TUN routing and TCP/UDP port forwarding with protocol hooks |
| [`net/gateway/forward`](../net/gateway/forward/) | Standalone TCP and UDP bridges, half-close and splice |
| [`net/capture`](../net/capture/) | Live capture with classic BPF filtering and recording |
| [`net/capture/rawcap`](../net/capture/rawcap/) | Device I/O through AF_PACKET, BSD BPF or Npcap |
| [`net/capture/pcap`](../net/capture/pcap/) | Classic pcap and pcapng file detection, reading, writing and filtering |
| [`net/packet`](../net/packet/) | Packet adapters and cached network and transport layers |
| [`net/packet/layers`](../net/packet/layers/) | Ethernet, ARP, IPv4/IPv6, TCP, UDP, ICMP and DNS codecs with checksums |
| [`net/packet/craft`](../net/packet/craft/) | Packet construction and injection through a device or `net.Conn` |
| [`net/packet/sniff`](../net/packet/sniff/) | Five-tuple flow tracking, TCP reassembly and analysis |
| [`net/packet/replay`](../net/packet/replay/) | Timed or rate-limited replay, looping and IP/MAC rewriting |
| [`net/netinfo`](../net/netinfo/) | Host interfaces, connection tables and traffic counters |
| [`net/netinfo/addr`](../net/netinfo/addr/) | List, add and delete interface addresses |
| [`net/netinfo/link`](../net/netinfo/link/) | Network interfaces and link state |
| [`net/netinfo/ethtool`](../net/netinfo/ethtool/) | Driver, speed and link negotiation details |
| [`net/netinfo/route`](../net/netinfo/route/) | List, add and delete host routes |

Import individual packages inside the `net/stream/` directory. For native backends,
permissions and integration tests, see [platform support](platform-support.md).

## Capture, host networking and gateways

### Live capture and injection

Use one filter source per capture. `WithExpr` compiles expressions for Ethernet
and DLT_NULL loopback devices,
`WithFilterInstructions` accepts classic BPF instructions and `WithFilterRaw`
accepts big-endian 8-byte instructions. Installation uses SO_ATTACH_FILTER on
Linux, BIOCSETF on BSD and pcap_setfilter on Windows. `capture.New` returns
an error if installation fails. Test for `rawcap.ErrFilterNotSupported` with
`errors.Is` when the backend has no filter API.

`rawcap.OpenLive` and `craft.NewAFPacketInjector` accept a Go interface name.
On Windows they also accept a native Npcap device path. Loopback uses DLT_NULL
framing. Supply bytes in the selected device's link format. Close the injector
via `io.Closer` when finished. Windows open errors include the interface and
Npcap diagnostic. For DLT_NULL the capture writer records link type zero. Both
output formats preserve the original length of a packet truncated by snaplen.

### Interface and route management

`addr.List("")` enumerates addresses. Windows accepts either the adapter GUID or
the friendly name. For an alias, put the host IP in `Address.IPNet.IP` and the
prefix in `Address.IPNet.Mask`. Select an interface by name or index. Use
`route.List(0)`, `route.List(4)` or `route.List(6)` for all, IPv4 or IPv6 routes.
On Windows and BSD a gateway alone denotes a default route. A directly connected
route or a link-local gateway needs an interface. Unsupported routing attributes
return an error matching `route.ErrNotSupported`.

`netinfo.Connections` reports TCP and UDP endpoints. Windows UDP entries contain
the local endpoint only. Linux supplies UID and inode. `ProtoCounters` uses keys
such as `Tcp.ActiveOpens`. The available counters depend on the system. Windows
uses the `Ip6`, `Tcp6`, `Udp6` and `Icmp6` prefixes for IPv6.

### IP routing through TUN devices

`gateway.OpenTUN(ctx, name)` opens a Linux tun interface, a macOS `utunN`,
a BSD `tunN` or a named Wintun adapter. Linux and macOS can choose a free
name when passed an empty string. On Windows the adapter is created if missing.
Configure interface addresses and host routes separately. A custom `gateway.TUN`
can also supply one raw IP datagram per read or write and must unblock on close.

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

`Run` owns the supplied devices and closes them on startup failure, cancellation
or `Stop`. Register distinct names and at least two devices. The gateway forwards
to the longest matching destination prefix, decrements TTL or Hop Limit and fixes
the IPv4 header checksum. It drops malformed, expired, unmatched and same-device
packets. Prefixes must be unique. A gateway runs once. TCP/UDP rules can share
that run with the TUN devices.

## Unified capture file API

All capture file formats live in `github.com/sofiworker/keel/net/capture/pcap`.
`NewReader(io.Reader)` detects classic pcap (microseconds/nanoseconds, either byte
order) and pcapng from the file signature without seeking. Both return the same
`Packet` type. `NewWriter` defaults to classic pcap; use
`WithFormat(pcap.FormatPCAPNG)` to select pcapng.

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

This example writes packet bytes to the default interface. Use
`WritePacket(*pcap.Packet)` to retain original length, interface ID, and options.
`Packet` includes `InterfaceID`, `LinkType`, `CapturedLen`, `OriginalLen`, `Options`,
and the existing classic `Header`. Register multiple pcapng interfaces with
`AddInterface` (IDs start at zero). If none exist, the first write to interface zero
registers one using `WithLinkType`, `WithSnapLen`, and `WithTimestampResolution`.
Classic pcap supports only interface zero.

`InterfaceInfo` reports interfaces already read; pcapng IDs are local to each
section. `NextBlock`, `CurrentSection`, block types, and section/interface options
all live in `pcap`. `NextBlock` returns `ErrUnsupportedFormat` for classic pcap.
`Header` returns a zero value for pcapng; use `CurrentSection` and `InterfaceInfo`
for its metadata. `FilterCopy` detects and retains the input format, preserving
pcapng sections, interfaces, packet options, and unknown blocks. Readers do not
close their input. `Writer.Close` flushes buffers and closes an underlying
`io.Closer`; `FilterCopy` also closes outputs implementing `io.Closer`.
Concurrent writes require caller synchronization. Future format implementations
and dispatch belong in this package, sharing the reader, writer, and packet API.

**Migration (breaking change):** `net/pcapng` has been removed. Import `github.com/sofiworker/keel/net/capture/pcap`;
`NewReader` now returns `(*Reader, error)`. Add `WithFormat(FormatPCAPNG)` when
creating a pcapng writer, and replace `WritePacket(id, data, ts, opts...)` with
`WritePacket(&pcap.Packet{InterfaceID: id, Data: data, Timestamp: ts, Options: opts})`.
Existing pcapng block, error, section, and interface option names retain their
names under `pcap`. `AddInterface` now takes a `uint32` link type (pcapng still
requires it to fit in `uint16`). `capture.Format` and its constants alias the
shared format definitions. `packet.FromPCAP` and `sniff.NewPcapSource` accept
both formats; `FromPCAPNG` and `NewPcapngSource` remain as alias entry points.

## Root package usage (reactor echo)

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

See the [server tests](../net/server_test.go) and [echo benchmarks](../net/echo_bench_test.go) for executable examples.

## Engine switching

```go
// Supply a readiness engine. The Windows reactor dispatches via Wake.
s := net.New(h, net.WithEngine(eng))

// Use busy polling on a server with a built-in epoll or kqueue engine.
busy := net.New(h, net.WithPollInterval(0))
```


## Serving HTTP with Listen

`net.Listen` returns a standard `net.Listener`. Pass it to `http.Server.Serve`
or to the Keel server's `http.Server.ServeContext`. To supply a specific engine,
pass `net.WithEngine(engine)` to `net.Listen`. The [HTTP round-trip test](../net/http_test.go)
uses `net/poller`, the Keel server and the client on a loopback socket.

```go
// The listener uses the platform reactor and implements net.Listener.
ln, err := net.Listen(":8080")
if err != nil {
    log.Fatal(err)
}
defer ln.Close()
httpSrv := &http.Server{Handler: echoHandler}
_ = httpSrv.Serve(ln) // consumed directly by net/http
```

Closing the listener stops new accepts and releases connections still queued
for `Accept`. Connections already returned by `Accept` remain usable. The
reactor shuts down after those connections close.

## Benchmarks

`go test -bench 'Echo' ./net/` compares the net reactor against stdlib net
echo round trips. Note: under virtualization kernel thread wakeups can cost
tens of µs and inflate the blocking engine's round trips (the engine's own
wake path is ~2.5µs, see `WithPollInterval(0)`); real hardware wakes in µs.
For throughput scenarios prefer the multi-connection benchmarks.

## Usage (layers)

```go
import "github.com/sofiworker/keel/net/packet/layers"
```
