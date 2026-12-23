# Model HTTP integration

**English** | [简体中文](zh-CN/agent-model-http.md) | [Documentation](README.md)

The `agent` package does not include a vendor-specific model HTTP adapter.
Implement `agent.Client` to translate `Request` and `Response` to the selected
provider protocol. Authentication helpers for ordinary HTTP clients are
available as `Authenticator`, `APIKeyAuth`, `BasicAuth`, `CachedTokenAuth` and
`AuthRoundTripper`.

Protocol adapters can also implement `StreamClient` and
`ContextCompactingClient` when the provider supports those capabilities.
