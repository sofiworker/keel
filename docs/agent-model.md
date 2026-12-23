# Model contracts

**English** | [简体中文](zh-CN/agent-model.md) | [Documentation](README.md)

[Source](../agent/) · `github.com/sofiworker/keel/agent`

The root `agent` package keeps model integration vendor-neutral. `Model` records
the logical ID, revision, context limits and capabilities. `Binding` combines a
Model with a `Client` and an optional `Counter`.

`Client.Generate` receives a complete `Request` and returns a `Response`.
Responses can finish with `stop`, `tool_calls`, `length`, `filtered` or provider
compaction. Length and filtered responses are committed as failed Turns while
retaining the model finish reason and Usage. `Response.ActualModel` is retained
in the model call record for auditing.

Applications provide protocol adapters by implementing `Client`. The package
does not select endpoints, credentials or vendor wire formats. `StreamClient`
adds streaming deltas, `ContextCompactingClient` adds an explicit compaction
endpoint, and `ClientHook` can wrap requests and responses. `WrapClient`
preserves those optional capabilities.
