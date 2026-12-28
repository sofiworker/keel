# Migration

**English** | [简体中文](zh-CN/migration.md) | [Documentation](README.md)

## Network imports

**Breaking change.** Replace the paths below after the `github.com/sofiworker/keel/`
prefix. For example, import `github.com/sofiworker/keel/net/http/client` for the
Keel client. The Go standard library uses the short import `"net/http"`.

| Previous path | Current path |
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

Update package arguments in scripts and CI too. Run `go test ./net/...` from the
Keel root to check the complete network tree. See the [package guide](networking.md).

## Repository and import paths

The module path is `github.com/sofiworker/keel`. Append the import path in the
table to this prefix to import a package.

### Package identifiers

Go selectors use the declared package name unless the caller supplies an alias.
For example, importing `github.com/sofiworker/keel/net/http/adapters/otel` makes
the package available as `httpotel`.

| Package | Import path | Declared package |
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

Use explicit aliases only where they clarify a collision with the standard library
or another dependency:

```go
import (
    stdhttp "net/http"
    keelhttp "github.com/sofiworker/keel/net/http"
)
```

## Instrumentation scope

The managed OTel adapter currently uses `github.com/sofiworker/keel/otel`
as its default scope name. The folder rename does not change that runtime string.
Use `WithInstrumentationName` to set an explicit name when dashboards or queries depend on it.

## Documentation paths

Root `README.md` is English; Chinese is `README.zh-CN.md`.
Detailed English guides live under `docs/`, with matching filenames under
`docs/zh-CN/`. Package-local READMEs and the former `README.en.md` files
have been consolidated into this documentation tree. Start at the [index](README.md).
