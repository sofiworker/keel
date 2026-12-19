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

Update package arguments in scripts and CI too. Run `go test ./net/...` from the
Keel root to check the complete network tree. See the [package guide](networking.md).

## Repository and import paths

The repository is now `github.com/sofiworker/keel`. Update the module prefix
from `github.com/sofiworker/gk`, then update the first package path segment:

| Previous | Current | Previous | Current |
| --- | --- | --- | --- |
| `gai` | `agent` | `gcache` | `cache` |
| `gcompress` | `compress` | `gconfig` | `config` |
| `gcrypt` | `crypt` | `ghttp` | `net/http` |
| `glog` | `log` | `gnet` | `net` |
| `gotel` | `otel` | `gpoller` | `net/poller` |
| `gresolver` | `net/resolver` | `gretry` | `retry` |
| `grx` | `rx` | `gsd` | `sd` |
| `gsql` | `sql` | `gerr` | `gerr` (unchanged) |

For `gnet` subpackages, apply the [network mapping](#network-imports) after
changing `gnet` to `net`. For example, `gnet/pcap` becomes `net/capture/pcap`.
The independent telemetry backend modules live at `otel/adapters/*`.

Update imports, application `require`/`replace` directives, scripts and CI working
directories, then run `go mod tidy` and application tests. The four backend modules
must also be checked separately.

## Package identifiers

Several folders currently retain their previous package declarations. Go takes the default
import identifier from the declaration, not from the last directory in the path:

| Directory | Declared package | Suggested explicit alias |
| --- | --- | --- |
| `cache` | `gcache` | `cache` |
| `net/http` | `ghttp` | `keelhttp` |
| `log` | `glog` | `keellog` |
| `net` | `gnet` | `keelnet` |
| `otel` | `gotel` | `telemetry` |
| `retry` | `gretry` | `retry` |
| `net/http/adapters/gotel` | `ghttpotel` | `httpotel` |

Existing detailed guides may use these declared identifiers. Explicit aliases make code work
with the current declarations and avoid collisions with standard or vendor packages:

```go
import (
    stdhttp "net/http"
    keelhttp "github.com/sofiworker/keel/net/http"
)
```

## Instrumentation scope

The managed OTel adapter currently uses `github.com/sofiworker/keel/gotel`
as its default scope name. The folder rename does not change that runtime string.
Use `WithInstrumentationName` to set an explicit name when dashboards or queries depend on it.

## Documentation paths

Root `README.md` is English; Chinese is `README.zh-CN.md`.
Detailed English guides live under `docs/`, with matching filenames under
`docs/zh-CN/`. Package-local READMEs and the former `README.en.md` files
have been consolidated into this documentation tree. Start at the [index](README.md).
