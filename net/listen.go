package net

import (
	"context"
	"fmt"
	stdnet "net"
	"sync"
	"time"
)

// Listen 创建由平台事件循环驱动的 TCP 监听器。返回的 stdnet.Listener
// 可直接传入标准库 http.Server.Serve 或 Keel 的 http.Server.ServeContext。
//
// Listen creates a TCP listener backed by the platform event loop. The returned
// stdnet.Listener can be passed to the standard library's http.Server.Serve or
// Keel's http.Server.ServeContext. Use [WithEngine] to supply a readiness engine.
func Listen(addr string, opts ...ServerOption) (stdnet.Listener, error) {
	return listenWithTimeout(addr, 5*time.Second, opts...)
}

func listenWithTimeout(addr string, timeout time.Duration, opts ...ServerOption) (stdnet.Listener, error) {
	l := &engineListener{ch: make(chan stdnet.Conn, 128), closed: make(chan struct{})}
	ready := make(chan struct{})
	l.srv = New(&passthroughHandler{ch: l.ch, ready: ready}, opts...)
	go func() {
		err := l.srv.Serve(addr)
		l.mu.Lock()
		l.serveErr = err
		l.mu.Unlock()
		l.once.Do(func() { close(l.closed) })
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ready:
		return l, nil
	case <-l.closed:
		if err := l.err(); err != nil {
			return nil, err
		}
		return nil, stdnet.ErrClosed
	case <-timer.C:
		l.srv.shutdown()
		return nil, fmt.Errorf("net: listen %s: timeout", addr)
	}
}

// engineListener 是引擎驱动的 stdnet.Listener 实现。
// engineListener is the engine-driven stdnet.Listener implementation.
type engineListener struct {
	srv      *Server
	ch       chan stdnet.Conn
	once     sync.Once
	closed   chan struct{}
	mu       sync.Mutex
	serveErr error
}

// Accept 返回下一个引擎驱动连接；Close 后返回错误。
// Accept returns the next engine-driven conn; returns an error after Close.
func (l *engineListener) Accept() (stdnet.Conn, error) {
	select {
	case c := <-l.ch:
		select {
		case <-l.closed:
			return nil, stdnet.ErrClosed
		default:
		}
		if c == nil {
			return nil, stdnet.ErrClosed
		}
		return c, nil
	case <-l.closed:
		err := l.err()
		if err == nil {
			err = stdnet.ErrClosed
		}
		return nil, err
	}
}

// Close 停止监听并关闭全部连接。
// Close stops the listener and closes every conn.
func (l *engineListener) Close() error {
	l.once.Do(func() {
		close(l.closed)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = l.srv.Stop(ctx)
	})
	return nil
}

// Addr 返回监听地址。
// Addr returns the listen address.
func (l *engineListener) Addr() stdnet.Addr { return l.srv.Addr() }

// err 返回服务错误。
// err returns the serve error.
func (l *engineListener) err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.serveErr
}

// passthroughHandler 把接受的连接透传给 Accept 通道；读数据仅入缓冲，
// 不触发额外处理（数据由用户的 Read 消费）。
//
// passthroughHandler relays accepted conns to the Accept channel; read data
// only enters the inbound buffer with no extra processing (consumed by the
// user's Read).
type passthroughHandler struct {
	ch    chan stdnet.Conn
	ready chan struct{}
}

func (p *passthroughHandler) OnBoot(_ *Server) error          { close(p.ready); return nil }
func (p *passthroughHandler) OnTraffic(_ Conn) Action         { return ActionNone }
func (p *passthroughHandler) OnClose(Conn, error)             {}
func (p *passthroughHandler) OnTick() (time.Duration, Action) { return time.Second, ActionNone }

// OnOpen 把连接交给 Accept；缓冲满时拒连。
// OnOpen hands the conn to Accept; refuses when the backlog is full.
func (p *passthroughHandler) OnOpen(c Conn) ([]byte, Action) {
	select {
	case p.ch <- c:
		return nil, ActionNone
	default:
		return nil, ActionClose
	}
}
