package gateway

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestStopBeforeRun(t *testing.T) {
	g := New(nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayStartupFailureReleasesResources(t *testing.T) {
	left, right := testTUN("left"), testTUN("right")
	rules := []Rule{{Protocol: "udp", Listen: "127.0.0.1:0", Upstream: "127.0.0.1:1"}, {Protocol: "unknown"}}
	g := New(rules, WithTUN(left, netip.MustParsePrefix("192.0.2.0/24")), WithTUN(right))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := g.Run(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected result %v", err)
	}
	for _, dev := range []*memoryTUN{left, right} {
		select {
		case <-dev.done:
		default:
			t.Fatal("device left open")
		}
	}
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayStopActiveBridge(t *testing.T) {
	backend := echoBackend(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	g := New([]Rule{{Listen: addr, Upstream: backend}})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	run := make(chan error, 1)
	go func() { run <- g.Run(ctx) }()
	var client net.Conn
	for ctx.Err() == nil {
		client, err = net.DialTimeout("tcp4", addr, 100*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err != nil || client == nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-run; err != nil {
		t.Fatal(err)
	}
	if _, err := client.Read(make([]byte, 1)); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("client still open: %v", err)
	}
}
