# Agent HTTP 传输

[English](../agent-http-transport.md) | **简体中文** | [文档目录](README.md)

根 `agent` 包使用标准 `net/http` 契约，没有独立的 transport 子包。
`AuthRoundTripper` 克隆请求，调用 `Authenticator`，然后交给指定的基础 Transport。
`NewAuthHTTPClient` 在保留原 Client 设置的同时套用认证。

`HTTPSource` 是向运行中的 Agent 投递用户消息的输入源和 Handler，返回排队 ID。
事件重放和流式响应通过 `Dispatch` 与 `Events` 暴露，HTTP/SSE 展示层由应用负责。
