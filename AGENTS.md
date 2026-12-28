# Keel repository guidelines

Keel is a collection of Go libraries under development (pre-v1.0.0). Do not use it
directly in production. Read the [development guide](docs/development.md) or
[中文开发说明](docs/zh-CN/development.md) for status, module boundaries and checks.
The [project standards](docs/development/README.md) explain how to apply these rules.
Upstream style and layout guides are references.

## Scope and Go code

- Keep changes focused. Preserve unrelated edits and avoid repository-wide reformatting.
  Remove code, options and fixtures made obsolete by the change. Keep regression coverage.
- Follow the [Go library standards](docs/development/backend-standards.md).
  Use `gofmt` on touched files, `camelCase` for local names, `PascalCase` for exported
  types and `snake_case.go` for filenames. Follow Go visibility rules for private types.
- Keep functions independently testable. Compose small interfaces and prefer
  `WithXxx` functional options for optional configuration.
- Put `ctx context.Context` first on blocking operations. Propagate cancellation and
  deadlines. Define resource ownership and goroutine shutdown. Use channels or mutexes
  to protect shared state and avoid mutable globals.
- Return early, wrap errors with context and avoid panics in library code. Export
  constants and errors that callers need to inspect. Keep logs concise, actionable
  and consistent with the package. Protect secrets and internal error details.
- Prefer Go APIs and system calls over shell commands. Isolate platform-specific code
  with build tags. Keep optional telemetry SDKs in their own adapter modules.
- Reuse the standard library and existing dependencies. For dependency changes, run
  `go mod tidy` in the affected module and review the diff. Use `go mod tidy -diff`
  for a read-only check.

## Tests and validation

- Cover every new or changed function with unit tests alongside the code in `*_test.go`.
  Use table-driven cases where helpful. During development run only the tests related
  to the change unless broader validation is explicitly required.
- Choose [checks by change](docs/development.md#checks). Root `./...` excludes
  the four modules under `otel/adapters/`. Check affected modules separately.
- Go changes must pass `golangci-lint` with the [repository configuration](.golangci.yml).
  The [CI workflow](.github/workflows/go.yml) specifies build tags and tool versions.

## Documentation and delivery

- Public behavior, API or flag changes require tests and updates to both root READMEs
  and relevant English and Chinese guides. Document breaking changes in the commit,
  [changelog](CHANGELOG.md) and [migration guide](docs/migration.md).
- Follow the [Git conventions](docs/development/git-conventions.md). Use Conventional
  Commits. Explain rationale and tradeoffs, link related issues and describe validation
  and any breaking changes in the PR.

## For AI coding agents

- Maintain an explicit plan and mark progress for multi-step work. Briefly state what
  you will do before running commands.
- Work offline. Use local sources and caches. Report missing prerequisites and continue
  independent checks. Do not add dependencies lightly.
- Before handoff run `make check` and `go test ./...` at the root. This is the explicit
  full-test step after focused tests. `make check` runs `go fmt` and can edit files.
  Protect unrelated work and report failed or skipped checks.
- Only commit, push, merge, tag, publish or deploy when explicitly authorized for that action.
