# Keel

<img align="right" src="docs/assets/mascot.svg" alt="Keel mascot" width="180">

**English** | [简体中文](README.zh-CN.md)

Composable Go libraries for HTTP, networking, caching, configuration, telemetry and agents.
A keel is the backbone of a ship; each package supplies a part of an application's foundation.

[![CI](https://github.com/sofiworker/keel/actions/workflows/go.yml/badge.svg?branch=master&event=push)](https://github.com/sofiworker/keel/actions/workflows/go.yml)
[![codecov](https://codecov.io/gh/sofiworker/keel/branch/master/graph/badge.svg)](https://app.codecov.io/gh/sofiworker/keel)
[![Go Reference](https://pkg.go.dev/badge/github.com/sofiworker/keel.svg)](https://pkg.go.dev/github.com/sofiworker/keel)

> **Under development, pre-v1.0.0. Do not use directly in production.**
> APIs and storage formats may change without compatibility guarantees.
> See [development status and usage restrictions](docs/development.md#development-status).

## Capabilities

| Area | Content | Documentation |
| --- | --- | --- |
| HTTP | Server, client, shared wire format, tracing and metrics middleware | [HTTP server](docs/http.md), [client](docs/http-client.md) |
| Networking | TCP reactor, BPF capture and injection, pcap/pcapng, framing, multiplexing, TUN routing and port forwarding | [Networking](docs/networking.md), [platform support](docs/platform-support.md) |
| Utilities | Cache, configuration, compression, cryptography, errors, logging, retries and reflection | [Package guides](docs/README.md#package-guides) |
| Infrastructure | DNS, service discovery, load balancing and SQL | [DNS](docs/dns.md), [discovery](docs/discovery.md), [SQL](docs/sql.md) |
| Telemetry | Backend-neutral tracing and metrics with four optional backend modules | [Telemetry](docs/telemetry.md) |
| Agents | Session loop, model requests, tool dispatch and request history preparation | [Agent loop tests](agent/loop_test.go) |

## Installation

**Breaking change for network imports.** HTTP, Poller and DNS now live under
`net/`. Existing network subpackages are grouped by responsibility. Update imports
using the [path mapping](docs/migration.md#network-imports).

The root module requires **Go 1.25.12+**. The OTel, OTLP and OTel Prometheus adapter
modules require **Go 1.26.0+**. Build-tagged HTTP generic methods require Go 1.27+.

```sh
go get github.com/sofiworker/keel
```

Optional backends currently use local replacements for development.
See [Installation](docs/installation.md) before using them in another project.

## Quick start

Import the package you need. Explicit aliases distinguish it from standard library packages:

```go
import (
    stdhttp "net/http"

    cache "github.com/sofiworker/keel/cache"
    http "github.com/sofiworker/keel/net/http"
)
```

[Usage](docs/usage.md) contains complete runnable HTTP and in-memory cache examples.
Typed HTTP routes decode request bodies lazily through `RequestOf.Data()`, which uses
the context shared by the handler and request. See the [HTTP server guide](docs/http.md#request-context).

Each HTTP server accepts one active `Run` or `Serve` call. A second start returns
`ErrServerRunning`. The [server guide](docs/http.md) covers upload limits,
SSE write timeouts, response callbacks and OpenAPI media types.

For UDP forwarding, import `github.com/sofiworker/keel/net/gateway/forward`.
Pass a local UDP socket and an upstream address to
`forward.NewUDPBridge`. Closing the bridge or the local socket releases active
sessions and lets `Start` return.

Create an Agent with a model `Binding` and an explicit prompt, then call
`a.Run(ctx, source, dispatch)`. The input source supplies user messages and
Dispatch receives committed events and optional streaming deltas. Use
`NewSession` or `RunWithSession` when the application needs explicit Session
selection. See [Agent SDK](docs/agent.md) and the [examples](docs/agent-examples.md).

## Documentation

| Document | Content |
| --- | --- |
| [Documentation index](docs/README.md) | All guides and package documentation |
| [Installation](docs/installation.md) | Toolchains, root module and optional backends |
| [Usage](docs/usage.md) | Complete examples and lifecycle conventions |
| [Architecture](docs/architecture.md) | Package responsibilities and dependency boundaries |
| [Migration](docs/migration.md) | Network imports, gk and g-prefixed package paths |
| [Platform support](docs/platform-support.md) | Network backends, privileges, Npcap and Wintun |
| [Development](docs/development.md) | [Project standards](docs/development/README.md), module checks and documentation conventions |
| [Release process](docs/release.md) | Versioning and publishing the five modules |
| [Changelog](CHANGELOG.md) | Recorded breaking changes |

Chinese documentation is in [docs/zh-CN](docs/zh-CN/README.md).

## Contributing

Report bugs through [GitHub issues](https://github.com/sofiworker/keel/issues) and submit
changes through pull requests. Include the package, Go version, OS and a minimal reproducer.
Follow the [Go library standards](docs/development/backend-standards.md),
[module checks](docs/development.md#checks) and [Git conventions](docs/development/git-conventions.md).

