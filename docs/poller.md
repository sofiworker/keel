# Poller

**English** | [简体中文](zh-CN/poller.md) | [Documentation](README.md)

[Source](../net/poller/) · `github.com/sofiworker/keel/net/poller`

Poller provides readiness and completion engines, a ring buffer and a timing wheel.
It depends only on the standard library and `golang.org/x/sys`. Use it directly
or supply an engine to the [TCP reactor](networking.md) with `gnet.WithEngine`.

## Engines

`NewEngine` returns an `EventEngine`: register read/write interests, update or delete
registrations, run `Poll`, enqueue work with `Wake`, and request shutdown with `Close`.
Handlers execute serially on the Poll goroutine and must return quickly.

Linux uses epoll. macOS, FreeBSD, NetBSD, OpenBSD and DragonFly BSD use kqueue.
Windows uses WSAPoll for native Winsock sockets. AIX and Solaris use poll(2).
Other targets return `ErrNotSupported`. The TCP reactor on Windows uses Go's
runtime network poller and can dispatch callbacks through a supplied engine.

`NewCompletionEngine` uses io_uring on Linux when the kernel permits it. On the
other supported targets it queues nonblocking reads and writes on the readiness
engine, in submission order per descriptor and direction. Windows accepts socket
handles. BSD supports sockets and pipes. Keep the descriptor and buffer valid
through completion. `OpTimeout` completes immediately. `OpAccept` and `OpConnect`
return an error. On the readiness backend, cancelling a pending operation reports
`context.Canceled`. Closing the engine reports `ErrClosed` for outstanding operations.
Callbacks run serially. Call `Close` from outside a callback.

`WithPollInterval` selects blocking waits (negative, default), busy polling (zero),
or a positive polling interval. Busy polling trades idle CPU for latency.
The exported errors include `ErrNotSupported`, `ErrClosed` and `ErrNotRegistered`.

## Validation

```sh
go test ./net/poller
```

Platform backends are selected by build tags. See [Platform support](platform-support.md)
before choosing a backend.
