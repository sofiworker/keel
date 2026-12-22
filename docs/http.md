# HTTP server

**English** | [简体中文](zh-CN/http.md) | [Documentation](README.md)

[Source](../net/http/) · `github.com/sofiworker/keel/net/http`

The currently declared package is `http`. It provides routing, typed request binding,
middleware and OpenAPI support on top of the standard library's `net/http`.
See the [handler example](usage.md#http-handler) and the [reactor listener example](networking.md#serving-http-with-listen).

## Server lifecycle and routes

One `Server` runs one listener at a time. Concurrent starts, including the TLS and
context variants, return `ErrServerRunning`. The caller keeps ownership of a rejected
listener. You can retry a failed listen. After `Shutdown` or `Close`, starts return
`ErrServerClosed`. Registering a health check again with the same name replaces it.

Register `/org/:org/files/:id` before `/org/:org/files/*path` to handle a single
file ID first and fall back to a nested path. A request for `/org/acme/files/a/b`
sets `org` to `acme` and `path` to `/a/b`. Repeating a method and normalized
template returns `ErrRouteConflict`.

## Parameter access

`Value` provides conversions returning errors and `Must*` methods for inputs
already guaranteed by a route contract:

```go
id := req.PathValue("id").MustInt64()
page := req.QueryValue("page").MustInt()
enabled := req.QueryValue("enabled").MustBool()
```

`MustString`, `MustInt`, `MustInt64`, `MustFloat64` and
`MustBool` panic when the value is missing or malformed.
Use error-returning conversions or `*Or` methods for unchecked external input.

## Request context

When middleware passes a derived context to `next`, the downstream handler's
`ctx`, `req.Context()` and `req.Raw.Context()` refer to that context. Typed body
decoding uses the same request context through `RequestOf.Data()`:

```go
user, err := req.Data()
```

Callers migrating from `req.Data(ctx)` should remove the argument. A custom
`Input.Decode` receives the current request context as its `ctx` argument.

## Performance options

Path validation, 405/Allow handling and body limits are enabled by default.
For traffic validated by a trusted gateway, these options reduce hot-path work:

```go
server := http.NewServer(
    http.WithUnsafeSkipPathValidation(),
    http.WithMethodNotAllowed(false),
)
```

Disabling method-not-allowed handling makes unmatched methods return 404.
`WithUnlimitedBody()` or `WithBodyLimit(-1)` disables a route body limit;
use only for trusted, rate-limited input.

## Uploads and decompression

`WithMaxBodyBytes` and its route override `WithBodyLimit` cap the transmitted body
before middleware reads it. `Decompress` can run globally or per route.
`WithDecompressMaxBytes` separately caps decoded bytes. Both limits default to
32 MiB and return 413 on overrun. Disabling the route limit leaves the decoded limit in place.

`FormInput` removes its temporary upload files when the request ends, including
when middleware copies the request. Close open files and copy any data you need
before returning from the handler.

## Responses, observation and SSE

An interim status such as 103 leaves the final status open. Status 101 commits the
upgrade. Error mapping accepts both `HTTPError` and `*HTTPError`, including wrapped
errors. The error handler receives `req.Context()` with the request ID even when
`Timeout` wraps `RequestID`.

`Observe`, access logs and the OpenTelemetry adapter record status and response size
after error handling. `RequestInfo.Err` is the error returned by the next handler.
Place `Observe` outside `Gzip` and `ETag` to include errors from the final write.
`Recovery` can discard buffered content on panic until the response is sent.
Custom middleware can use `defer resp.OnFinish(fn)` to read final values before
the server recycles the request. A standalone `Response` runs the callback immediately.

When the writer supports deadlines, `NewSSEWriter` applies the serving HTTP server's
write timeout to each event or heartbeat and clears it between writes. The default
is 15 seconds. Request context deadlines still apply to the whole stream.

## OpenAPI and rate limiting

Routes participate in `OpenAPIDocument` by default. Use `WithOpenAPIHidden()`
or `WithOpenAPIExpose(bool)` for internal and health routes.

OpenAPI uses the media types declared by the selected input and output codecs.
`FormInput` advertises URL-encoded and multipart forms, and `TextOutput` advertises
`text/plain`. Custom codecs can implement `MediaTyped` with `MediaTypes() []string`.
Explicit codecs without a declaration default to JSON in the document.

Rate limiting uses the framework error handler by default. Supply
`WithRateLimitRejectHandler` for a custom response; Retry-After is still written:

```go
http.WithRateLimitRejectHandler(func(ctx context.Context, req *http.Request, resp *http.Response) error {
    resp.WriteHeader(http.StatusTooManyRequests)
    _, err := resp.Write([]byte(`{"error":"rate limit"}`))
    return err
})
```

Here `http` denotes the standard library and `http` the Keel package.

## WebSocket routes

`WS(path, handler, opts...)` uses the same argument order as other routes.
The handler is `func(context.Context, *http.Request, *http.Response) error`.
It invokes the chosen WebSocket library's upgrade function and owns the resulting connection:

```go
route := http.WS("/ws", websocketHandler,
    http.WithMiddleware(auth),
    http.WithDoc("Chat", "WebSocket endpoint"),
)
```

Keel does not implement the WebSocket protocol or provide an upgrade wrapper.
The former WebSocket wrapper package was removed; choose a protocol library in your application.
Route behavior is covered by [WebSocket tests](../net/http/websocket_test.go).

WS registers a GET route with Server, Group and route middleware plus the normal error chain.
`WithInput`/`WithOutput` do not apply. Route metadata is `RouteWebSocket`;
OpenAPI describes the 101 handshake, not message protocols.
Exclude incompatible compression, timeout or response-cache middleware.
Authentication and rate limiting can apply. HTTP server shutdown does not automatically
close hijacked connections; the handler owns their shutdown.
