# Built-in tools

**English** | [简体中文](zh-CN/agent-builtin-tools.md) | [Documentation](README.md)

The root `agent` package provides tool contracts, authorization and Sandbox
capabilities. It does not currently ship a general-purpose built-in file or
shell tool package. Applications construct `Spec` values and decide which
Sandbox operations are exposed to a model.

Large inputs and tool outputs can use the built-in `ArtifactStore` integration.
When a model supports tools, the SDK exposes the restricted `read_artifact`
tool for references belonging to the current Session.
