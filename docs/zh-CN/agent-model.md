# 模型契约

[English](../agent-model.md) | **简体中文** | [文档目录](README.md)

[源码](../../agent/) · `github.com/sofiworker/keel/agent`

根 `agent` 包保持模型集成与厂商无关。`Model` 记录逻辑 ID、版本、Context
限制和能力。`Binding` 将 Model 与 `Client` 及可选的 `Counter` 组合起来。

`Client.Generate` 接收完整 `Request` 并返回 `Response`。响应结束原因包括
`stop`、`tool_calls`、`length`、`filtered` 和提供方压缩。`length` 与 `filtered`
会作为失败 Turn 提交，同时保留模型结束原因和 Usage。`Response.ActualModel`
会写入模型调用记录，便于审计。

应用通过实现 `Client` 提供具体协议适配器。包本身不选择端点、凭据或厂商线
格式。提供方支持时可以实现 `StreamClient`、`ContextCompactingClient`，也可以
用 `ClientHook` 和 `WrapClient` 装饰请求与响应。
