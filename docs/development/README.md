# Keel development standards

**English** | [简体中文](../zh-CN/development/README.md) | [Development](../development.md) | [Documentation](../README.md)

[AGENTS.md](../../AGENTS.md) summarizes repository rules and agent responsibilities.
Use the local standards below for design and review. Check each module's `go.mod`,
the [Makefile](../../Makefile), [lint configuration](../../.golangci.yml) and
[CI workflow](../../.github/workflows/go.yml) for the exact toolchain and checks.

## Find the rule for a change

| Change | Keel rule | Guide |
| --- | --- | --- |
| Add an API or option | Compose small interfaces. Prefer `WithXxx` options and document defaults. | [Packages and APIs](backend-standards.md#packages-and-public-apis) |
| Block or start a goroutine | Pass the context first. Define who cancels, waits and releases resources. | [Context and ownership](backend-standards.md#context-concurrency-and-ownership) |
| Return an error | Preserve causes callers need to inspect. Only expose safe messages over HTTP. | [Errors and logs](backend-standards.md#errors-logs-and-application-boundaries) |
| Add a dependency or system call | Reuse existing packages. Keep SDK dependencies in their adapters and isolate platform code with build tags. | [Dependencies and platforms](backend-standards.md#dependencies-and-platforms) |
| Change Go code | Format touched files. Cover each changed function in adjacent tests and run lint with the CI configuration. | [Unit tests](backend-standards.md#tests) · [Checks](../development.md#checks) |
| Change telemetry | Check affected backend modules separately. Root tests cover the HTTP middleware and core contracts. | [Backend checks](../development.md#telemetry-backends) |
| Change public behavior | Update tests, both READMEs and affected guides. Record breaking changes and migration steps. | [Delivery checklist](../development.md#changes-and-releases) |
| Add or move a guide | Update both language indexes and verify translation, source and license links. | [Documentation](../development.md#documentation-conventions) |
| Prepare a commit or PR | Keep one verifiable change in scope. Use Conventional Commits and explain tradeoffs and test results. | [Git conventions](git-conventions.md) |

## Upstream references

The following snapshots are reading material. Apply Keel's package layout, dependency
policy and [checks](../development.md#checks) when a reference offers other choices.

| Local snapshot | When to consult it | Pinned source |
| --- | --- | --- |
| [Uber Go Style Guide](uber-go-style-guide.md) | [Errors](uber-go-style-guide.md#errors), [test tables](uber-go-style-guide.md#test-tables) and [functional options](uber-go-style-guide.md#functional-options) | [uber-go/guide at `1d60a91`](https://github.com/uber-go/guide/blob/1d60a91aa5e87d443002e23c21903c49489dbde5/style.md) |
| [Standard Go Project Layout](golang-project-layout.md) | [Package visibility and command layout](golang-project-layout.md#go-directories) before moving code | [golang-standards/project-layout at `a9d6fae`](https://github.com/golang-standards/project-layout/blob/a9d6fae7015527b10550ebb6d6b71a71b1ef5ea7/README.md) |

Project Layout describes community conventions. Only introduce directories Keel needs.
Go's [Organizing a Go module](https://go.dev/doc/modules/layout) is an online supplement.

The two snapshots were copied on 2026-12-03. Their relative links to translations,
images and examples refer to the upstream repositories. Only the listed files and
[Uber's Apache 2.0 license](uber-go-guide.LICENSE) are stored here. Project Layout
had no separate license file at the pinned revision.

## Integrity check

Run from `docs/development/` with `sha256sum`. Each file should report `OK`.

```sh
sha256sum -c - <<'SHA256'
9f29ffce482b9c31a6cd7aa82ec7e4333972ddaed10ffa8344e8bcb5348cc09a  uber-go-style-guide.md
521f05a1955ae80c1e4080e5810aa8ec882fe333be7675272ab79fc84a1b32aa  golang-project-layout.md
a6cba85bc92e0cff7a450b1d873c0eaa2e9fc96bf472df0247a26bec77bf3ff9  uber-go-guide.LICENSE
SHA256
```

Keep upstream files verbatim. When updating a snapshot, update the revision, source
notes, license information and checksums together. Keep Keel-specific rules in the
local standards.
