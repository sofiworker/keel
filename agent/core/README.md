# Agent core

`agent/core` is an SDK for running a session against a model and registered
tools. An `Agent` holds the prompt, client, tool definitions, approval policy,
and optional context limits. Each `Session` has its own input queue, history,
and runtime context.

```text
Normal / Immediate ──▶ one priority queue ──▶ Session Loop
                                                   │
History ── restore ──▶ runtime Context ◀── accepted messages
                              │                    ▲
                              ▼                    │
                     Client → LLM → Response ──────┤
                                        │          │
                                        │   approval → tool results
                                        ▼
                                     Dispatch → file / SSE
```

## Input and execution

The application configures the agent once, then starts one loop for each
session. The same session accepts messages from multiple application
handlers while its loop is running.

```go
agent, err := core.New(core.ChatClient{
    Endpoint: endpoint,
    Model:    model,
    APIKey:   apiKey,
})
if err != nil {
    return err
}
session, err := agent.NewSession(ctx, history)
if err != nil {
    return err
}
done := make(chan error, 1)
go func() {
    done <- session.Run(ctx, dispatch)
}()

// An input handler can call Enqueue while Run is active.
if err := session.Enqueue(core.Message{Role: core.User, Text: input}, core.Normal); err != nil {
    return err
}
// The application calls CloseInput when it is finished sending messages.
session.CloseInput()
return <-done
```

Submit messages with `session.Enqueue(message, core.Normal)` or
`core.Immediate`. The queue orders immediate messages before normal messages
and preserves arrival order within each priority. The session loop takes
normal messages between turns. Immediate messages wake the loop, interrupt
the current turn, and start a new model request. Immediate messages already
queued together take their turns in order. Committed history retains
the interrupted turn. A late model response cannot change the new turn.
A tool that finishes after interruption can record its result on the old
turn while the session is running. Tool side effects already performed persist.

Register a tool with `ToolSpec`, which binds its model-facing definition to
a Go function. `WithPermission` configures per-call approval. A denied call
or a tool execution error becomes a tool result. The loop records results by
call ID and requests the model again once the batch is complete.

`session.Run(ctx, dispatch)` processes the queue until it is closed
and drained, the context is cancelled, or execution fails. Close the input
with `session.CloseInput()`. `Dispatch` receives committed model responses
in order. It can write to a file or send SSE and runs independently of model
execution. Run attempts delivery of recorded responses before returning an
execution error. Context cancellation may stop delivery. Destination errors
are returned after delivery drains.

## Context and history

```text
Session
  +-- History     turn records, summaries, and provider checkpoints
  +-- Context     runtime message queue and model budget
        +-- Compaction   summary client and its input budget
```

Create a session with `agent.NewSession(ctx, core.History{})` or pass a saved
`History`. `session.History()` returns a snapshot for application storage.
History contains turn messages, tool calls and results, interruption state,
and the latest compacted prefix. The runtime context is rebuilt from that
history and then updated incrementally. After restoration, pending tool
calls wait for `session.ReportToolResult`. Schedulers and tools control their
own recovery, so restoration can continue a turn without rerunning a tool.
The input queue is in memory.

`WithContextBudget` accepts a model-specific request counter and its input
limit after reserving output space. Counters account for the prompt, tool
definitions, messages, and references. `WithCompaction` uses a separate
client to summarize a prefix of complete turns with the previous summary.
When a request exceeds budget, Context validates the compacted request on a
snapshot. Session commits the new context and its history summary together
while the initiating turn is still active. Compaction preserves the active turn.
An oversized request returns `ErrContextLimit` if compaction cannot make it fit.

`ChatClient` sends the current request to a Chat Completions endpoint.
A continuation-capable client returns a `ContinuationID`. Its next request
includes the ID and messages added since that response, alongside the full
context. The session saves the checkpoint with history. Interruption,
compaction, or offloading an assistant response resets the checkpoint when
the model context changes.

## Payload offload

`WithOffload(store, inlineBytes)` puts oversized user, assistant, and tool
text in an application-owned `ArtifactStore`. The model receives a preview
and artifact ID. Put long documents in the store first and attach their
references to a user message to retain the user's instruction verbatim.
Large model-generated tool arguments are archived in the store. The active
exchange and the tool executor use the original arguments. A restored
exchange reads them from the store. Applications can expose their own tool
for reading artifacts in pages.

See `example_test.go` for a running session that receives a second input
after its first reply. It uses `ChatClient` with a local test endpoint.
Run it with `go test ./agent/core -run ExampleSession_Run -v`.
