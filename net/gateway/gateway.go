// Package gateway 提供 IPv4/IPv6 TUN 路由及 TCP/UDP 端口转发。
// Package gateway routes IP packets between TUN devices and forwards TCP and
// UDP ports with optional protocol-aware hooks.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/sofiworker/keel/net/gateway/forward"
)

// Rule 是端口转发规则。
// Rule is one port-forwarding rule.
type Rule struct {
	// Listen 本地监听地址（如 ":8080"）。
	Listen string
	// Upstream 转发目标（如 "10.0.0.1:80"）。
	Upstream string
	// Protocol：tcp（默认）或 udp。
	Protocol string
}

// ErrAlreadyRun reports reuse of a single-run Gateway.
var ErrAlreadyRun = errors.New("gateway: already run")

// Gateway runs L3 routing and L4 forwarding rules.
type Gateway struct {
	rules []Rule

	logger  *log.Logger
	handler forward.ProtocolHandler
	bufSize int
	timeout time.Duration

	ports   []*tunPort
	mu      sync.Mutex
	cancel  context.CancelCauseFunc
	stopped bool
	done    chan struct{}
}

// Option 配置网关。
// Option configures the gateway.
type Option func(*Gateway)

// WithLogger 设置日志器。
// WithLogger sets the logger.
func WithLogger(l *log.Logger) Option {
	return func(g *Gateway) {
		if l != nil {
			g.logger = l
		}
	}
}

// WithProtocolHandler 为全部 TCP 转发设置协议感知改写钩子
// （大小端转换等，见 forward.ProtocolHandler）。
//
// WithProtocolHandler sets the protocol-aware rewrite hook for all TCP
// forwards (byte-order conversion etc., see forward.ProtocolHandler).
func WithProtocolHandler(h forward.ProtocolHandler) Option {
	return func(g *Gateway) { g.handler = h }
}

// WithBufferSize 设置 TCP 桥接缓冲大小。
// WithBufferSize sets the TCP bridge buffer size.
func WithBufferSize(n int) Option {
	return func(g *Gateway) {
		if n > 0 {
			g.bufSize = n
		}
	}
}

// WithTimeout 设置 TCP 桥接读超时。
// WithTimeout sets the TCP bridge read timeout.
func WithTimeout(d time.Duration) Option {
	return func(g *Gateway) { g.timeout = d }
}

// New 创建网关（规则在 Run 时生效）。
// New creates a gateway (rules take effect on Run).
func New(rules []Rule, opts ...Option) *Gateway {
	g := &Gateway{rules: append([]Rule(nil), rules...), logger: log.Default(), done: make(chan struct{})}
	for _, o := range opts {
		o(g)
	}
	return g
}

// Run starts the configured gateways and waits for Stop, cancellation or an
// I/O error. One Gateway owns one run and all devices supplied via WithTUN.
func (g *Gateway) Run(ctx context.Context) (runErr error) {
	g.mu.Lock()
	if g.cancel != nil {
		g.mu.Unlock()
		return ErrAlreadyRun
	}
	ctx, cancel := context.WithCancelCause(ctx)
	g.cancel = cancel
	if g.stopped {
		cancel(nil)
	}
	g.mu.Unlock()
	defer close(g.done)
	var workers sync.WaitGroup
	var listeners []io.Closer
	defer func() {
		cancel(nil)
		for _, ln := range listeners {
			_ = ln.Close()
		}
		for _, port := range g.ports {
			if port.device != nil {
				if err := port.device.Close(); err != nil {
					runErr = errors.Join(runErr, fmt.Errorf("gateway: close %s: %w", port.device.Name(), err))
				}
			}
		}
		workers.Wait()
	}()
	routes, err := g.routes()
	if err != nil {
		return err
	}
	var config net.ListenConfig
	for _, rule := range g.rules {
		if ctx.Err() != nil {
			break
		}
		switch rule.Protocol {
		case "", "tcp":
			ln, err := config.Listen(ctx, "tcp", rule.Listen)
			if err != nil {
				return fmt.Errorf("gateway: listen %s: %w", rule.Listen, err)
			}
			listeners = append(listeners, ln)
			workers.Go(func() {
				if err := g.serveTCP(ctx, ln, rule.Upstream, &workers); err != nil {
					cancel(err)
				}
			})
		case "udp":
			packet, err := config.ListenPacket(ctx, "udp", rule.Listen)
			if err != nil {
				return fmt.Errorf("gateway: listen %s: %w", rule.Listen, err)
			}
			bridge, err := forward.NewUDPBridge(packet.(*net.UDPConn), rule.Upstream, forward.UDPConfig{Logger: g.logger})
			if err != nil {
				_ = packet.Close()
				return fmt.Errorf("gateway: UDP upstream %s: %w", rule.Upstream, err)
			}
			listeners = append(listeners, bridge)
			workers.Go(func() {
				if err := bridge.Start(); err != nil {
					cancel(fmt.Errorf("gateway: UDP bridge: %w", err))
				}
			})
		default:
			return fmt.Errorf("gateway: unknown protocol %q", rule.Protocol)
		}
	}
	for _, port := range g.ports {
		workers.Go(func() {
			if err := port.forward(ctx, routes); err != nil {
				cancel(err)
			}
		})
	}
	<-ctx.Done()
	if cause := context.Cause(ctx); !errors.Is(cause, context.Canceled) {
		return cause
	}
	return nil
}

// Stop cancels Run and waits for listeners, devices and active bridges.
func (g *Gateway) Stop(ctx context.Context) error {
	g.mu.Lock()
	g.stopped = true
	cancel := g.cancel
	g.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel(nil)
	select {
	case <-g.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *Gateway) serveTCP(ctx context.Context, ln net.Listener, upstream string, workers *sync.WaitGroup) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("gateway: accept: %w", err)
		}
		workers.Go(func() { g.forwardTCP(ctx, upstream, conn) })
	}
}

func (g *Gateway) forwardTCP(ctx context.Context, upstream string, local net.Conn) {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	remote, err := dialer.DialContext(ctx, "tcp", upstream)
	if err != nil {
		if ctx.Err() == nil {
			g.logger.Printf("gateway: dial %s: %v", upstream, err)
		}
		_ = local.Close()
		return
	}
	bridge := forward.NewProtocolAwareBridge(local, remote, forward.TCPConfig{
		BufferSize: g.bufSize,
		Logger:     g.logger,
		Timeout:    g.timeout,
	}, &forward.ByteOrderConfig{ProtocolHandler: g.handler})
	stop := context.AfterFunc(ctx, func() { _ = bridge.Close() })
	defer stop()
	_ = bridge.Start()
}
