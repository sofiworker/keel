# Model context

**English** | [简体中文](zh-CN/agent-context.md) | [Documentation](README.md)

[Source](../agent/context.go) · `github.com/sofiworker/keel/agent`

`Context` builds a frozen `Request` before each model call. It combines the
system prompt, history groups, labels, tool definitions and continuation state.
`PreparedRequest` contains the request, a `Measurement`, the effective hard
input limit and a SHA-256 request digest.

Inject a model-specific `Counter` through `Binding.Counter` when JSON-byte
estimation is insufficient. Without one, `Token` provides a conservative
estimate. When the model declares a hard input limit and measurement is
unknown, every mode except provider compaction returns `ErrBudgetUnknown`.

`CompactionDisabled`, `CompactionProvider`, `CompactionLocalSync` and
`CompactionLocalAsync` select the compaction path. Local compaction uses a
`Compactor`, while provider compaction uses `ContextCompactingClient` and a
serializable `ContinuationState`. Candidates are checked against the exact
covered groups before they are applied.

Large message content and parts can be written to an `ArtifactStore`. The
context keeps a reference and preview. When the model supports tools, the SDK
adds `read_artifact` and limits reads to references visible in the Session.
