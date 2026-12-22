# HTTP 服务端

[English](../http.md) | **简体中文** | [文档目录](README.md)

[源码](../../net/http/) · `github.com/sofiworker/keel/net/http`

`http` 提供基于 `net/http` 的路由、泛型请求绑定、中间件和 OpenAPI 工具。
参见[处理函数示例](usage.md#http-处理函数)与[接入 reactor 监听器的示例](networking.md#通过-listen-提供-http-服务)。

## 服务生命周期与路由

一个 `Server` 同时只能运行一个监听器。重复调用启动方法（包括 TLS 和 Context 版本）会返回
`ErrServerRunning`，被拒绝的监听器仍由调用方管理。监听失败后可重试。调用 `Shutdown` 或
`Close` 后再次启动会返回 `ErrServerClosed`。同名健康检查会由新注册的检查替换。

先注册 `/org/:org/files/:id`，再注册 `/org/:org/files/*path`，即可优先匹配单个文件 ID，
再匹配多级路径。访问 `/org/acme/files/a/b` 时，`org` 为 `acme`，`path` 为 `/a/b`。
重复注册同一方法和规范化后的同一路径模板会返回 `ErrRouteConflict`。

## 参数访问

`Value` 同时提供返回错误的转换方法和适用于已由路由契约保证的 `Must*` 方法：

```go
id := req.PathValue("id").MustInt64()
page := req.QueryValue("page").MustInt()
enabled := req.QueryValue("enabled").MustBool()
```

`MustString`、`MustInt`、`MustInt64`、`MustFloat64` 和 `MustBool` 在参数缺失或格式不合法时 panic。外部输入应优先使用对应的错误返回方法或 `*Or` 方法。

## 请求上下文

中间件将派生后的 context 传给 `next` 后，下游 handler 的 `ctx`、`req.Context()` 和
`req.Raw.Context()` 都会使用该 context。类型化请求体通过 `RequestOf.Data()` 惰性解码，
解码器接收同一个请求 context：

```go
user, err := req.Data()
```

从 `req.Data(ctx)` 迁移时请移除参数。自定义 `Input.Decode` 的 `ctx` 参数也会收到当前请求 context。

## 性能选项

默认配置保留请求路径校验、405/`Allow` 处理和请求体上限。对于已经由可信网关完成校验的流量，可以显式使用：

```go
s := http.NewServer(
    http.WithUnsafeSkipPathValidation(),
    http.WithMethodNotAllowed(false),
)
```

这两个选项会减少热路径工作：关闭路径校验后不再扫描请求路径，关闭 method-not-allowed 后方法不匹配直接按 404 处理。请求体限制可按路由使用 `WithUnlimitedBody()` 或 `WithBodyLimit(-1)` 关闭；仅应对可信、已限流的请求使用。

## 上传与解压

`WithMaxBodyBytes` 和路由级的 `WithBodyLimit` 在中间件读取请求体前限制传输字节数。
`Decompress` 可全局或按路由挂载，`WithDecompressMaxBytes` 单独限制解压后的字节数。
两项默认上限均为 32 MiB，读取超限时返回 413。关闭路由限额后，解压限额仍然生效。

请求结束时，服务器会清理 `FormInput` 创建的上传临时文件，包括中间件复制请求的情况。
请在处理函数返回前关闭已打开的文件，并复制需要保留的内容。

## 响应、观测与 SSE

发送 103 等临时状态后仍可写最终状态，101 会提交协议升级。`HTTPError` 和 `*HTTPError`
都支持直接返回或包装后返回。错误处理器收到的上下文与 `req.Context()` 一致，
即使 `Timeout` 在 `RequestID` 外层，也可读取请求 ID。

`Observe`、访问日志和 OpenTelemetry 适配器在错误处理结束后记录状态码和响应大小。
`RequestInfo.Err` 保留下游返回的错误。将 `Observe` 放在 `Gzip` 和 `ETag` 外层，
即可观察到最后一次写出时的错误。发生 panic 时，`Recovery` 可丢弃尚未发出的缓冲内容。
自定义中间件可通过 `defer resp.OnFinish(fn)` 在服务器回收请求对象前读取最终结果。
手动创建的 `Response` 会立即执行回调。

底层写入器支持截止时间时，`NewSSEWriter` 对每次事件和心跳写入分别应用 HTTP 服务器的写超时，
两次写入之间清除截止时间。默认写超时为 15 秒。请求上下文的截止时间仍对整个流生效。

## OpenAPI 与限流

路由默认进入 `OpenAPIDocument`。内部或健康检查路由可以使用 `WithOpenAPIHidden()`，也可以用 `WithOpenAPIExpose(bool)` 显式控制是否生成文档。

OpenAPI 根据所选编解码器声明的媒体类型生成文档。`FormInput` 支持 URL 编码表单和 multipart 表单，
`TextOutput` 对应 `text/plain`。自定义编解码器可实现 `MediaTyped` 接口的 `MediaTypes() []string`
方法。显式指定的编解码器未声明媒体类型时，文档默认使用 JSON。

限流中间件达到上限时默认走框架错误处理；需要自定义响应时可配置 `WithRateLimitRejectHandler`，`Retry-After` 仍会自动写入：

```go
http.WithRateLimitRejectHandler(func(ctx context.Context, req *http.Request, resp *http.Response) error {
    resp.WriteHeader(http.StatusTooManyRequests)
    _, err := resp.Write([]byte(`{"error":"rate limit"}`))
    return err
})
```


## WebSocket 路由

`WS(path, handler, opts...)` 使用与其他路由一致的“路径、处理函数、选项”参数顺序。
处理函数签名为 `func(context.Context, *http.Request, *http.Response) error`；
用户在函数中调用所选 WebSocket 库的 `Upgrade(resp, req.Raw, ...)`，并负责消息处理和关闭连接。

```go
route := http.WS("/ws", websocketHandler,
    http.WithMiddleware(auth),
    http.WithDoc("Chat", "WebSocket endpoint"),
)
```

http 不实现 WebSocket 协议，也不定义连接包装或升级适配器。原来的 `http/ws`
包已移除；使用方需要迁移到自己选择的库。升级路由行为见 [WebSocket 测试](../../net/http/websocket_test.go)。

`WS` 注册 GET 路由，保留 Server、Group 和路由中间件，以及正常的错误处理链。
`WithInput` / `WithOutput` 不适用。路由元信息为 `RouteWebSocket`，OpenAPI 描述握手
成功时的 `101` 响应，不描述 WebSocket 消息协议。
压缩、超时、响应缓存等 HTTP 中间件需要由使用方避开升级路由；鉴权和限流可以正常使用。
升级后连接由 handler 管理，服务器的 HTTP 优雅关闭不会自动关闭已接管的连接。
