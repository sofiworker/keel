# Agent SDK

**English** | [简体中文](zh-CN/agent.md) | [Documentation](README.md)

The SDK is the root Go package at `github.com/sofiworker/keel/agent`. There are
no `agent/core`, `agent/runtime`, `agent/model`, or `agent/tool` subpackages.
The implementation guide is [agent/README.md](../agent/README.md), and the
design notes are [agent/DESIGN.md](../agent/DESIGN.md).

## Execution

Create an Agent with a `Binding` and an explicit `Prompt`.

```go
runner, err := agent.New(
    agent.Binding{Model: model, Client: client},
    agent.WithPrompt(agent.StaticPrompt("Answer briefly.")),
)
if err != nil {
    return err
}
err = runner.Run(ctx, agent.PromptsSource("hello"), dispatch)
```

`Run` creates a persistent session on first use and continues the current
session on later calls. `NewSession` creates and selects a session without
running input. `RunWithSession` loads a stored session by ID. `Chat` runs one
temporary request without reading or writing the Store.

The Agent owns the execution loop. It records Turns, model calls, tool
executions, approvals, context snapshots, compaction records, artifacts and
ordered events. A cancelled run keeps pending input in that session's queue.
Queues are isolated by Session ID when switching with `RunWithSession`. Pending
queue contents are in-memory and are not checkpointed. The Source should
redeliver unacknowledged input after a process restart. Its `InputWriter` is
valid only while `Source.Run` is active.

## Model and input contracts

`Model`, `Binding`, `Client`, `Request` and `Response` are vendor-neutral
contracts. Applications provide the model protocol adapter through `Client`.
`Counter` supplies model-specific input measurement when the conservative JSON
byte counter is insufficient. `StreamClient` enables streaming output and
`ClientHook` decorates requests and responses.

`Source` implementations include `SourceFunc`, `MessagesSource`,
`PromptsSource`, `FileSource`, `ChanSource`, `TextChanSource`, `TopicSource`
and `HTTPSource`. `Dispatch` receives committed events and optional streaming
deltas. `Events` reads committed events by sequence for replay.

## Tools and environments

`Spec` and `Toolset` define dynamic tools. `ToolPolicy` and `ToolAuthorizer`
control availability, automatic authorization and approval requests. Deferred
tools return an `ExecutionID` and later use `ReportToolResult`.

`Sandbox` exposes a mediated `FileSystem` and `Executor`. The package includes
memory and local file-system implementations, while applications provide file
tools and command policies through `ToolProvider`.

## Context and storage

`Context` builds each model request, measures the effective input, renders
labels and supports local or provider compaction. Large text and parts can be
stored in an `ArtifactStore` and exposed through `read_artifact` when the model
supports tools.

`MemoryStore` provides copy-on-read snapshots, revision checks, operation
deduplication and event history. Durable storage is supplied by implementing
the `Store` interfaces. Store creation and commit failures stop external work
without leaving an in-memory session selected when creation did not succeed.

See [Agent examples](agent-examples.md), [Model contracts](agent-model.md),
[Context](agent-context.md), [Tools](agent-tools.md), [Sandbox](agent-sandbox.md)
and [Session storage](agent-session.md) for focused details.
