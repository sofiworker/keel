# Agent HTTP transport

**English** | [简体中文](zh-CN/agent-http-transport.md) | [Documentation](README.md)

The root `agent` package uses the standard `net/http` contracts. It does not
provide a separate transport subpackage. `AuthRoundTripper` clones a request,
applies an `Authenticator` and sends it through the supplied base transport.
`NewAuthHTTPClient` wraps an existing client while preserving its settings.

`HTTPSource` is an input source and handler for enqueueing user messages into a
running Agent. It returns an accepted queue ID. Event replay and streaming
responses are exposed through `Dispatch` and `Events`, leaving the HTTP/SSE
presentation layer to the application.
