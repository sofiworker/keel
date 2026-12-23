# 会话存储

[English](../agent-session.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/store.go) · `github.com/sofiworker/keel/agent`

`Store` 由 `SessionReader`、`SessionWriter` 和 `EventReader` 组合而成。内置的
`MemoryStore` 会在存储边界复制数据，检查期望修订号，按 `OperationID` 去重，
并保存有序事件。

提交会拒绝改写已有消息、工具调用、模型调用和终止 Turn。应用可以通过
`WithStore` 注入持久 Store。持久实现应保证 Checkpoint 与事件原子提交，并保持
相同的复制、修订检查和操作去重语义。

SDK 没有内置磁盘或数据库 Store。进程重启持久性由注入的 Store 实现负责。
