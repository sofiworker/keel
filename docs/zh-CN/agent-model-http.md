# 模型 HTTP 集成

[English](../agent-model-http.md) | **简体中文** | [文档目录](README.md)

`agent` 包不包含厂商专用的模型 HTTP 适配器。应用实现 `agent.Client`，将
`Request` 和 `Response` 转换为目标提供方协议。普通 HTTP Client 的认证辅助能力
包括 `Authenticator`、`APIKeyAuth`、`BasicAuth`、`CachedTokenAuth` 和
`AuthRoundTripper`。

提供方支持时，也可以实现 `StreamClient` 和 `ContextCompactingClient`。
