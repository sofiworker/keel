# Poller

[English](../poller.md) | **简体中文** | [文档目录](README.md)

[源码](../../net/poller/) · `github.com/sofiworker/keel/net/poller`

Poller 提供就绪与完成引擎、环形缓冲和时间轮，仅依赖标准库与 `golang.org/x/sys`。
可独立使用，也可通过 `gnet.WithEngine` 将引擎传入 [TCP reactor](networking.md)。

## 引擎

`NewEngine` 返回 `EventEngine`，支持注册读写兴趣、修改或删除注册、
`Poll` 事件循环、`Wake` 投递任务与 `Close` 请求关闭。
Handler 在 Poll goroutine 内串行执行，需要快速返回。

Linux 使用 epoll，macOS、FreeBSD、NetBSD、OpenBSD 和 DragonFly BSD 使用 kqueue。
Windows 使用 WSAPoll 监听原生 Winsock 套接字，AIX、Solaris 使用 poll(2)。
其余目标返回 `ErrNotSupported`。Windows TCP 服务器使用 Go 运行时网络轮询器，
也可以通过调用方传入的引擎分派回调。

Linux 的 `NewCompletionEngine` 使用 io_uring，可用性取决于内核支持和权限。
其他受支持系统通过就绪引擎执行非阻塞读写，同一描述符的同一方向按提交顺序处理。
Windows 支持套接字，BSD 支持套接字和管道。请保持描述符和缓冲区有效，直到回调完成。
`OpTimeout` 立即完成，`OpAccept` 和 `OpConnect` 返回错误。就绪后端取消待处理操作时，
回调收到 `context.Canceled`，关闭时剩余操作收到 `ErrClosed`。回调串行执行，
请在回调外调用 `Close`。

`WithPollInterval` 的负值表示阻塞等待（默认），零表示 busy polling，
正值表示定时轮询；busy polling 用空闲 CPU 换取延迟。
公开错误包括 `ErrNotSupported`、`ErrClosed` 和 `ErrNotRegistered`。

## 验证

```sh
go test ./net/poller
```

平台实现由 build tag 选择，使用前请阅读[平台支持](platform-support.md)。
