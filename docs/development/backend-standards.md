# Go library development standards

**English** | [简体中文](../zh-CN/development/backend-standards.md) | [Project standards](README.md) | [Documentation](../README.md)

Keel publishes reusable Go packages. Start with the caller's use case and the
[package boundaries](../architecture.md). Put the change in the smallest package that
owns the behavior.

## Packages and public APIs

- Keep related code and tests together. Create a package when it has a distinct
  responsibility. Use `internal/` to restrict imports where needed. Avoid catch-all
  `utils` packages, empty directories and layers copied from a service template.
- Keep public interfaces small and compose them where callers need more capabilities.
  Export the constants, sentinel errors and types that callers need to make decisions.
  Document defaults, zero values, ownership and concurrency guarantees.
- Prefer functional options for optional configuration. Follow the package's existing
  option type. For example, [`config.New`](../../config/config.go) accepts
  `config.WithFile(path)` and `config.WithEnvPrefix(prefix)`. Test both omitted and
  explicit options, including invalid inputs and precedence where applicable.
- Keep functions independently testable. Use `camelCase` for locals and unexported
  names, `PascalCase` for exported types and functions, and `snake_case.go` for files.
  Preserve initialisms like `HTTP` and `ID`. Run `gofmt` on touched files.
- When retiring an API during pre-v1 development, remove obsolete paths, options and
  fixtures in the same change. Avoid keeping aliases or duplicate configuration keys
  solely for retired behavior. Document [breaking changes](git-conventions.md#commits-and-pull-requests)
  and preserve implementations and tests for supported platforms and Go versions.

## Context, concurrency and ownership

- Accept `ctx context.Context` first for blocking operations. Propagate cancellation
  and deadlines through calls, retries and waits. When a request already owns the
  context, use that same context. For example, [`RequestOf.Data()`](../../net/http/request_of.go)
  passes the request context to its decoder.
- Specify who starts, stops and waits for each goroutine. Provide an exit path on
  failure, cancellation and shutdown. Protect shared state with channels or mutexes.
  Avoid mutable globals and background work in `init`.
- Document who closes a listener, response body or store. For slices, maps and pooled
  buffers, state how long the caller may retain them. Copy data that must outlive a
  borrowed buffer. Release owned resources on every return path.

## Errors, logs and application boundaries

- Return early on errors. Add the failed operation and wrap with `%w` when callers
  should inspect the cause. Use `errors.Is` or `errors.As` for decisions. Avoid
  panics for recoverable input or runtime failures.
- Log once where the failure can be acted on. Follow the package logger and include
  safe operational context. Keep credentials, request bodies and tokens out of logs.
- Keep shared protocol logic in [`net/http/wire`](../http-wire.md). Keep routing and
  retry decisions with the server and client. The application chooses its success
  response format and database schema. Keel's [SQL helpers](../sql.md) support
  caller-defined models and migrations.
- Treat [`HTTPError.Message`](../../net/http/error_mapping.go) as public text.
  `ErrorResponseOf` can return it verbatim. Never put raw causes, stacks, SQL, internal
  paths or secrets there. Test the HTTP status and client-visible body separately.

## Dependencies and platforms

- Prefer the standard library, existing Keel packages and current dependencies. Before
  adding a library, explain the gap and check its maintenance, license, security,
  transitive dependencies, minimum Go version and target support. Use local source,
  module metadata and cached docs when offline. Record anything you could not verify.
- Keep telemetry vendor SDKs under [`otel/adapters/`](../../otel/adapters/). The root
  [`otel`](../telemetry.md) contracts stay independent. Run `go mod tidy` in the
  module whose dependencies changed. Review `go.mod` and `go.sum`, then verify with
  `go mod tidy -diff`.
- Preserve the root module's `CGO_ENABLED=0` cross-builds on supported `amd64` and
  `arm64` targets. The race detector needs cgo on supported hosts. Discuss any required
  cgo dependency, architecture restriction or license exception with the maintainer
  before introducing it.
- Prefer Go APIs and system calls to executing commands. Place platform code and tests
  in matching files with `//go:build` constraints. Preserve working backends on
  [supported platforms](../platform-support.md). Return an identifiable error for an
  unavailable capability, as [`poller.NewEngine`](../../net/poller/engine_unsupported.go)
  does with `poller.ErrNotSupported`.
- Isolate newer syntax with version tags. The HTTP client keeps its
  [function API](../../net/http/client/generic.go) available at the module minimum and
  adds [generic methods](../../net/http/client/generic_go127.go) under `//go:build go1.27`.

## Tests

Cover every new or changed function in adjacent `*_test.go` files. Use table-driven
cases for related inputs. For a fix, reproduce the failure and assert the caller-visible
result. Keep unit tests local and deterministic. Use the `integration` tag for tests
requiring live resources or privileges and report the reason for any skip.

| Behavior | What to verify | Local example |
| --- | --- | --- |
| Options | Defaults, overrides and merge order | [Config tests](../../config/config_test.go) |
| Lazy decoding | Shared context, one decode across copies and cached failures | [Request tests](../../net/http/request_of_test.go) |
| Concurrent shutdown | Wakeups, exit and errors after close | [Poller tests](../../net/poller/engine_lifecycle_test.go) |

Select the [checks for the affected modules](../development.md#checks) before handoff.
