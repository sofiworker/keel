# Agent examples

**English** | [简体中文](zh-CN/agent-examples.md) | [Documentation](README.md)

Executable examples live next to the root `agent` package. They use local fake
clients and in-memory components, so no model credentials or network access are
required.

| Example | Source | What it shows |
| --- | --- | --- |
| Basic Run | [example_test.go](../agent/example_test.go) | Binding, prompt, source, tool loop, dispatch and session continuation |
| Sources and Chat | [example_sources_test.go](../agent/example_sources_test.go) | Temporary Chat, file/HTTP/topic sources, queue editing and cancellation |
| Compaction and streaming | [example_modes_test.go](../agent/example_modes_test.go) | Local/provider compaction, streaming deltas and deferred tool results |
| Workspace | [example_workspace_test.go](../agent/example_workspace_test.go) | Memory and local filesystems, workspace resolution and executor binding |
| Full integration | [example_full_test.go](../agent/example_full_test.go) | Store recovery, policies, labels, offload and event replay |

Run all examples from the repository root.

```sh
go test ./agent -run Example -count=1 -v
```

The package API is documented in [Agent SDK](agent.md) and the implementation
guide in [agent/README.md](../agent/README.md). There is no ignored
`agent/examples` tree and no separate runtime or tool package.
