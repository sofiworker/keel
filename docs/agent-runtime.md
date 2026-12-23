# Agent execution

**English** | [简体中文](zh-CN/agent-runtime.md) | [Documentation](README.md)

[Source](../agent/agent.go) · `github.com/sofiworker/keel/agent`

The root `Agent` type owns model calls, tools, input scheduling, context
updates and Store commits. Create it with `New` or `NewAgent` and provide an
explicit `WithPrompt` option.

The public lifecycle is as follows.

- `NewSession` creates and selects a persistent Session. It accepts
  `WithSessionModel` and `WithSessionWorkspace`.
- `Run` creates a Session on first use and continues the selected Session.
- `RunWithSession` loads a Session by ID and runs it.
- `Chat` executes one temporary request without Store I/O.

Only one entry point runs an Agent at a time. A cancelled run commits an
interrupted Turn and keeps unconsumed input in that Session's queue. Each
Session has an isolated queue, so switching Session IDs cannot execute an old
Session's pending messages in the new Session. Pending queue contents exist in
memory and are not part of the Store checkpoint, so a Source must redeliver
unacknowledged messages after process restart. An `InputWriter` is valid for
the lifetime of its `Source.Run` call.

Model failures and tool failures are recorded in the Checkpoint. Store commit
failures return `ErrCheckpoint` and stop subsequent external work. Approval
decisions, deferred tool results, input edits and cancellation use the Agent
control methods while the run is active.
