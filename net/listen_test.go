//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows || aix || solaris

package net

import (
	"context"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

type closeTrackingListener struct {
	stdnet.Listener
	closeDone chan struct{}
	closeOnce sync.Once
}

func (l *closeTrackingListener) Close() error {
	err := l.Listener.Close()
	l.closeOnce.Do(func() { close(l.closeDone) })
	return err
}

// TestListenStdlibHTTPServer 覆盖核心目标场景：标准库 http.Server 直接
// 消费引擎驱动的 Listener/Conn（http 经 Serve(ln) 同理，零改动）。
//
// TestListenStdlibHTTPServer covers the key scenario: a stdlib http.Server
// consuming the engine-driven Listener/Conn directly (http works the same
// via Serve(ln) with zero changes).
func TestListenStdlibHTTPServer(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello-"+r.URL.Path)
	})}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		<-done
	}()

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + ln.Addr().String() + "/engine")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "hello-/engine" {
		t.Fatalf("body = %q", body)
	}
}

// TestListenShutdownDrainsActiveHTTPRequest verifies that closing a Listener
// stops new accepts without aborting an HTTP request already in flight.
func TestListenShutdownDrainsActiveHTTPRequest(t *testing.T) {
	rawListener, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ln := &closeTrackingListener{Listener: rawListener, closeDone: make(chan struct{})}
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "completed")
	})}
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(ln) }()

	type responseResult struct {
		body string
		err  error
	}
	responseDone := make(chan responseResult, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/drain")
		if err != nil {
			responseDone <- responseResult{err: err}
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("status = %d, want 200", resp.StatusCode)
		}
		responseDone <- responseResult{body: string(body), err: err}
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		_ = ln.Close()
		t.Fatal("handler did not start")
	}

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		shutdownDone <- srv.Shutdown(ctx)
	}()
	select {
	case <-ln.closeDone:
	case <-time.After(3 * time.Second):
		close(release)
		_ = srv.Close()
		t.Fatal("Listener.Close did not return")
	}
	close(release)

	select {
	case got := <-responseDone:
		if got.err != nil {
			t.Fatalf("HTTP response after Shutdown: %v", got.err)
		}
		if got.body != "completed" {
			t.Fatalf("body = %q, want completed", got.body)
		}
	case <-time.After(3 * time.Second):
		_ = srv.Close()
		t.Fatal("HTTP request did not finish")
	}
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = srv.Close()
		t.Fatal("Shutdown did not return")
	}
	select {
	case err := <-serveDone:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve = %v, want http.ErrServerClosed", err)
		}
	case <-time.After(3 * time.Second):
		_ = srv.Close()
		t.Fatal("Serve did not return")
	}
}

func TestListenCloseReclaimsQueuedConnections(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()
	listener := ln.(*engineListener)
	client, err := stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for listener.srv.CountConnections() == 0 {
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("connection was not accepted")
		}
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("Listener.Close: %v", err)
	}
	select {
	case <-listener.srv.done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop after queued connection was closed")
	}
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("client Read after listener close = %v, want io.EOF", err)
	}
}

func TestListenClosePreservesAcceptedConnections(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	listener := ln.(*engineListener)
	first, err := stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	deadline := time.Now().Add(3 * time.Second)
	for listener.srv.CountConnections() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("first connection was not accepted")
		}
		time.Sleep(time.Millisecond)
	}
	accepted, err := ln.Accept()
	if err != nil {
		t.Fatalf("Accept first connection: %v", err)
	}
	defer accepted.Close()

	queued, err := stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer queued.Close()
	for listener.srv.CountConnections() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("second connection was not accepted")
		}
		time.Sleep(time.Millisecond)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("Listener.Close: %v", err)
	}

	if _, err := accepted.Write([]byte("alive")); err != nil {
		t.Fatalf("write on accepted connection after listener close: %v", err)
	}
	_ = first.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, len("alive"))
	if _, err := io.ReadFull(first, got); err != nil || string(got) != "alive" {
		t.Fatalf("read after listener close = %q, %v", got, err)
	}
	_ = queued.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := queued.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("queued connection read after listener close = %v, want EOF", err)
	}

	_ = accepted.Close()
	select {
	case <-listener.srv.done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop after accepted connections were closed")
	}
}

// TestListenRawConn 覆盖裸 stdnet.Conn 语义：读写、截止时间、半关闭。
func TestListenRawConn(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	accCh := make(chan stdnet.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accCh <- c
		}
	}()
	client, err := stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	accepted := <-accCh
	defer accepted.Close()

	// 客户端 → 服务端。
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(accepted, buf); err != nil {
		t.Fatalf("server read: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("got %q", buf)
	}

	// 服务端 → 客户端。
	if _, err := accepted.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	buf = make([]byte, 4)
	if _, err := io.ReadFull(client, buf); err != nil {
		t.Fatalf("client read: %v", err)
	}
	if string(buf) != "pong" {
		t.Fatalf("got %q", buf)
	}

	// 截止时间语义。
	_ = accepted.SetReadDeadline(time.Now().Add(40 * time.Millisecond))
	start := time.Now()
	if _, err := accepted.Read(make([]byte, 1)); err == nil || !isTimeout(err) {
		t.Fatalf("Read = %v, want timeout", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("deadline took %v", time.Since(start))
	}

	// 半关闭：客户端 CloseWrite，服务端应读到 EOF。
	// 刷新读截止（前面设的 40ms 截止已过期，否则会先于 FIN 命中）。
	_ = accepted.SetReadDeadline(time.Now().Add(3 * time.Second))
	tc := client.(*stdnet.TCPConn)
	if err := tc.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	buf = make([]byte, 1)
	if _, err := accepted.Read(buf); err != io.EOF {
		t.Fatalf("after half-close Read = %v, want io.EOF", err)
	}
}

// TestListenReadDeadlineExtensionAffectsPendingRead verifies that changing a
// deadline while Read is blocked replaces its original timeout.
func TestListenReadDeadlineExtensionAffectsPendingRead(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer ln.Close()

	acceptedCh := make(chan stdnet.Conn, 1)
	go func() {
		c, acceptErr := ln.Accept()
		if acceptErr == nil {
			acceptedCh <- c
		}
	}()
	client, err := stdnet.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var accepted stdnet.Conn
	select {
	case accepted = <-acceptedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("Accept did not return")
	}
	defer accepted.Close()

	if err := accepted.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatalf("initial SetReadDeadline: %v", err)
	}
	readDone := make(chan struct {
		n   int
		b   byte
		err error
	}, 1)
	go func() {
		var b [1]byte
		n, readErr := accepted.Read(b[:])
		readDone <- struct {
			n   int
			b   byte
			err error
		}{n: n, b: b[0], err: readErr}
	}()
	time.Sleep(20 * time.Millisecond)
	if err := accepted.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("extended SetReadDeadline: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := client.Write([]byte{'x'}); err != nil {
		t.Fatalf("client Write: %v", err)
	}
	select {
	case got := <-readDone:
		if got.err != nil {
			t.Fatalf("Read after deadline extension: %v", got.err)
		}
		if got.n != 1 || got.b != 'x' {
			t.Fatalf("Read = (%d, %q), want (1, x)", got.n, got.b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read did not return after data arrived")
	}
}

// TestListenCloseSemantics 覆盖 Close 后 Accept 报错与幂等。
func TestListenCloseSemantics(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	acceptDone := make(chan error, 1)
	go func() {
		_, err := ln.Accept()
		acceptDone <- err
	}()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	select {
	case err := <-acceptDone:
		if !errors.Is(err, stdnet.ErrClosed) {
			t.Fatalf("Accept after Close = %v, want net.ErrClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked Accept did not return after Close")
	}
	if _, err := ln.Accept(); err == nil {
		t.Fatal("Accept after Close = nil error")
	}
	select {
	case <-ln.(*engineListener).srv.done:
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop after Close")
	}
}

// TestListenBadAddr 覆盖非法地址即刻失败。
func TestListenBadAddr(t *testing.T) {
	if _, err := Listen("[::invalid]:1"); err == nil {
		t.Fatal("Listen with invalid IP = nil error")
	}
	if _, err := Listen("bad:host:1"); err == nil {
		t.Fatal("Listen with bad host = nil error")
	}
}

// TestListenConcurrent 覆盖并发连接。
func TestListenConcurrent(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}()
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			conn, err := stdnet.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			msg := strings.Repeat("x", 4096)
			if _, err := conn.Write([]byte(msg)); err != nil {
				t.Error(err)
				return
			}
			got := make([]byte, len(msg))
			if _, err := io.ReadFull(conn, got); err != nil {
				t.Error(err)
				return
			}
			if string(got) != msg {
				t.Error("echo mismatch")
			}
		}(i)
	}
	wg.Wait()
}

type waitForShutdown struct{ EventHandler }

func (waitForShutdown) OnBoot(s *Server) error {
	<-s.stopping
	return nil
}

// Even if an initialization callback stalls, a timed-out listener releases
// its bound socket and the serving goroutine terminates.
func TestListenStartupTimeout(t *testing.T) {
	var srv *Server
	ln, err := listenWithTimeout("127.0.0.1:0", 50*time.Millisecond, func(s *Server) {
		srv = s
		s.handler = waitForShutdown{s.handler}
	})
	if err == nil || ln != nil {
		t.Fatalf("unexpected result %v %v", ln, err)
	}
	select {
	case <-srv.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Serve still running after startup timeout")
	}
	if srv.Addr() == nil {
		t.Fatal("listener did not bind")
	}
	rebound, err := stdnet.Listen("tcp4", srv.Addr().String())
	if err != nil {
		t.Fatalf("listener still bound: %v", err)
	}
	_ = rebound.Close()
}
