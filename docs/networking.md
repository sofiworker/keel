# Networking

**English** | [简体中文](zh-CN/networking.md) | [Documentation](README.md)

[Source](../net/) · `github.com/sofiworker/keel/net`

Import individual packages under `github.com/sofiworker/keel/`. For example,
`github.com/sofiworker/keel/net/http` provides the Keel HTTP server and `net/http`
refers to the Go standard library. For upgrades, see the [import mapping](migration.md#network-imports).

## Package map

| Relative path | Purpose |
| --- | --- |
| [`net`](../net/) | TCP reactor, protocol detection and a standard-library-compatible listener (package `gnet`) |
| [`net/poller`](poller.md) | Readiness and completion engines, ring buffer and timing wheel |
| [`net/http`](http.md) | HTTP server, routing and middleware (package `ghttp`) |
| [`net/http/client`](http-client.md) | HTTP requests, retries and streaming responses |
| [`net/http/wire`](http-wire.md) | Shared decoding, media types, SSE and status codes |
| [`net/http/adapters/gotel`](http-telemetry.md) | HTTP tracing and metrics middleware |
| [`net/resolver`](dns.md) | DNS resolvers and resolv.conf parsing |
| [`net/stream/actor`](../net/stream/actor/) | One worker per connection with a serial mailbox |
| [`net/stream/codec`](../net/stream/codec/) | Length-field, delimiter, line, fixed-length and HTTP framers |
| [`net/stream/mux`](../net/stream/mux/) | Yamux-compatible streams, per-stream flow control, FIN and ping |
| [`net/gateway`](../net/gateway/) | Rule-based TCP/UDP port forwarding with protocol hooks |
| [`net/gateway/forward`](../net/gateway/forward/) | Standalone TCP and UDP bridges, half-close and splice |
| [`net/capture`](../net/capture/) | Live capture with classic BPF filtering and recording |
| [`net/capture/rawcap`](../net/capture/rawcap/) | Live capture through AF_PACKET, BSD BPF or Npcap |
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

On Windows, `rawcap.OpenLive` returns the interface name and Npcap diagnostic when opening fails.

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

**Migration (breaking change):** `gnet/pcapng` has been removed. Import `github.com/sofiworker/keel/net/capture/pcap`;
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

See the [server tests](../net/server_test.go) and [echo benchmarks](../net/echo_bench_test.go) for executable examples.

## Engine switching

```go
// Supply a readiness engine.
s := gnet.New(h, gnet.WithEngine(eng))

// Use busy polling on a server with a built-in epoll or kqueue engine.
busy := gnet.New(h, gnet.WithPollInterval(0))
```


## Serving HTTP with Listen

`gnet.Listen` returns a standard `net.Listener`. Pass it to `http.Server.Serve`
or to the Keel server's `ghttp.Server.ServeContext`. To supply a specific engine,
pass `gnet.WithEngine(engine)` to `gnet.Listen`. The [HTTP round-trip test](../net/http_test.go)
uses `net/poller`, the Keel server and the client on a loopback socket.

```go
// The listener uses the platform reactor and implements net.Listener.
ln, err := gnet.Listen(":8080")
if err != nil {
    log.Fatal(err)
}
defer ln.Close()
httpSrv := &http.Server{Handler: echoHandler}
_ = httpSrv.Serve(ln) // consumed directly by net/http
```

## Benchmarks

`go test -bench 'Echo' ./net/` compares the gnet reactor against stdlib net
echo round trips. Note: under virtualization kernel thread wakeups can cost
tens of µs and inflate the blocking engine's round trips (the engine's own
wake path is ~2.5µs, see `WithPollInterval(0)`); real hardware wakes in µs.
For throughput scenarios prefer the multi-connection benchmarks.

## Usage (layers)

```go
import "github.com/sofiworker/keel/net/packet/layers"
```
