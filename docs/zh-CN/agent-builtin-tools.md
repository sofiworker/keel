# 内置工具

[English](../agent-builtin-tools.md) | **简体中文** | [文档目录](README.md)

根 `agent` 包提供工具契约、授权和 Sandbox 能力，当前没有通用的内置文件或 Shell
工具包。应用构造 `Spec`，自行决定向模型暴露哪些 Sandbox 操作。

较大的输入和工具输出可以使用内置的 `ArtifactStore` 集成。模型支持工具时，SDK
提供受限的 `read_artifact`，只能读取当前 Session 的可见引用。
