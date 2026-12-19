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

Linux uses epoll; macOS and supported BSD systems use kqueue.
Other platforms currently return `ErrNotSupported`.
The Linux io_uring completion interface is separate; availability depends on kernel support.

`WithPollInterval` selects blocking waits (negative, default), busy polling (zero),
or a positive polling interval. Busy polling trades idle CPU for latency.
The exported errors include `ErrNotSupported`, `ErrClosed` and `ErrNotRegistered`.

## Validation

```sh
go test ./net/poller
```

Platform backends are selected by build tags. See [Platform support](platform-support.md)
before choosing a backend.
