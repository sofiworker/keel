# Development

**English** | [简体中文](zh-CN/development.md) | [Documentation](README.md)

[Project standards](development/README.md) · [Go library design](development/backend-standards.md) · [Checks](#checks) · [Git conventions](development/git-conventions.md) · [AGENTS.md](../AGENTS.md)

## Development status

**Keel is under development (pre-v1.0.0). Do not use it directly in production.**
This status applies to the whole repository and takes precedence over feature guides.
APIs, defaults and storage formats may change without compatibility guarantees.
Production scale, security and compatibility have yet to be validated.

Use Keel for internal experiments, prototypes, learning and development integration.
For other uses, first confirm the version, stability and migration path with the
maintainer or wait for v1.0.0. Pushing, tagging, publishing and deploying each
require explicit maintainer authorization.

## Repository layout

Keel is a collection of Go libraries. Identify the package and its owning module
before choosing checks. Paths below are relative to the repository root.

| Location | Responsibility |
| --- | --- |
| `agent/` | Model and tool execution, sessions, context and sandbox |
| `cache/`, `config/`, `log/`, `compress/`, `crypt/`, `err/` | Application utilities, data and errors |
| `net/`, `net/poller/`, `net/resolver/` | Reactor, streams, gateways, packets, capture, host networking, event engines and DNS |
| `net/http/`, `net/http/client/`, `net/http/wire/` | HTTP server, client and shared protocol primitives |
| `otel/`, `net/http/adapters/otel/` | Telemetry interfaces and HTTP middleware in the root module |
| `otel/adapters/*/` | Four independent backend modules with their own dependencies |
| `retry/`, `rx/`, `sd/`, `sql/` | Retries, reflection, discovery and database utilities |

The [root module](../go.mod) and native Prometheus adapter require Go 1.25.12+.
The OTel, OTLP and OTel Prometheus adapters require Go 1.26.0+. Use Go 1.27+ for
the HTTP client's build-tagged generic methods and for repository-wide `gofmt`.
See [Installation](installation.md) and [Architecture](architecture.md).

## Checks

### During development

Start with the affected packages. For example, to change lazy HTTP decoding, run
the focused regression first, then test the package with the race detector.

```sh
go test ./net/http -run '^TestRequestOfCopiesShareDecoder$'
go test -race ./net/http
```

Run commands from the repository root unless stated otherwise. AI agents work offline
using local tools and cached modules. Report missing prerequisites and skipped checks.

### Root module

[AGENTS.md](../AGENTS.md) requires both commands before an agent hands off a change.

```sh
make check
go test ./...
```

`make check` runs `go fmt`, `go vet` and `go test`. It can rewrite Go files.
Inspect the working tree first. For read-only formatting and vet/test checks use
`make fmt-check` and `make ci`. Neither `make check` nor `make ci` includes lint.

| Change | Additional check |
| --- | --- |
| Documentation | Run `git diff --check`. Verify links, heading anchors, translations and commands, including those in new files. |
| Go code | `golangci-lint run --build-tags=integration ./...` matches root CI tags. `make lint` uses the default tags. |
| Dependencies | Run `go mod tidy` in the changed module, review the diff and verify with `go mod tidy -diff`. |
| Concurrent state or lifecycle | Run `go test -race` on affected packages. `make test-race` covers the root module. |
| OS-specific code or build tags | `make check-cross` vets and compiles root tests with the integration tag for 13 targets. It does not run them on the target OS. |
| Live network or device access | Check [platform prerequisites](platform-support.md) before `make test-integration`. Review the skip summary from [checkskips](../scripts/checkskips/). |

### Telemetry backends

**Root `go test ./...` stops at nested module boundaries.** Check the affected adapter
and its consumers. Changes to the shared `otel` contracts can affect all four.
Use the following POSIX loop for all backends, or run its four checks inside one
adapter directory. Race testing requires a supported host with cgo enabled.

```sh
for adapter in otel prometheus otlp otelprometheus; do
    (
        cd "otel/adapters/$adapter" &&
        go mod tidy -diff &&
        go vet ./... &&
        go test -race ./... &&
        golangci-lint run ./...
    ) || exit 1
done
```

`make check-adapters` runs formatting, vet and regular tests in all four modules.
`make check-matrix` runs the [shell matrix](../scripts/test_matrix.sh) for the root,
adapters and cross-compilation. On Windows use [test_matrix.ps1](../scripts/test_matrix.ps1).
Its adapter tests omit `-race` and its cross-build uses `go build` after vet.
See the [Makefile](../Makefile), [lint configuration](../.golangci.yml) and
[CI workflow](../.github/workflows/go.yml) for exact targets, versions and coverage jobs.

## Documentation conventions

- Keep [README.md](../README.md) and [README.zh-CN.md](../README.zh-CN.md) as project
  introductions. Put detailed guides in `docs/` and matching translations in
  `docs/zh-CN/`. Avoid duplicate guides in source directories.
- Link each topic to its translation and index. Add new topics to both indexes.
  When moving a page, check relative links to code, licenses and heading anchors.
- Verify examples, defaults, Go versions and package identifiers against the source.
  A [package identifier](migration.md#package-identifiers) can differ from its import path.

## Changes and releases

- [ ] Cover each new or changed function in adjacent tests. Record commands, results and skips.
- [ ] For public behavior, API or flag changes, update both READMEs and affected guides.
- [ ] Mark breaking changes in the commit and READMEs. Update the [changelog](../CHANGELOG.md)
      and [migration guide](migration.md) with the impact and replacement usage.
- [ ] Follow [Git conventions](development/git-conventions.md) for scope, Conventional Commits
      and PR rationale. Follow the [release process](release.md) for authorized releases.
