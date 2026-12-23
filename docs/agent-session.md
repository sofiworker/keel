# Session storage

**English** | [简体中文](zh-CN/agent-session.md) | [Documentation](README.md)

[Source](../agent/store.go) · `github.com/sofiworker/keel/agent`

`Store` is composed from `SessionReader`, `SessionWriter` and `EventReader`.
`MemoryStore` is the built-in implementation. It copies data across storage
boundaries, checks the expected revision, deduplicates an `OperationID` and
keeps ordered events.

Commits reject rewrites to existing messages, tool calls, model calls and
terminal Turns. A persistent Store can replace `MemoryStore` through
`WithStore`. It must provide atomic checkpoint and event commits and should
preserve the same copy, revision and operation-deduplication guarantees.

The SDK does not provide a disk or database Store. Restart durability belongs
to the injected Store implementation.
