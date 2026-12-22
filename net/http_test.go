//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows || aix || solaris

package net_test

import (
	"context"
	"errors"
	"testing"
	"time"

	keelnet "github.com/sofiworker/keel/net"
	keelhttp "github.com/sofiworker/keel/net/http"
	"github.com/sofiworker/keel/net/http/client"
	"github.com/sofiworker/keel/net/poller"
)

func TestHTTPWithPoller(t *testing.T) {
	type reply struct{ Message string }
	server := keelhttp.NewServer()
	route := keelhttp.Get("/hello", func(context.Context, keelhttp.RequestOf[keelhttp.NoDataType]) (reply, error) {
		return reply{Message: "hello"}, nil
	})
	if err := server.Register(route); err != nil {
		t.Fatal(err)
	}

	engine, err := poller.NewEngine()
	if errors.Is(err, poller.ErrNotSupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	ln, err := keelnet.Listen("127.0.0.1:0", keelnet.WithEngine(engine))
	if err != nil {
		_ = engine.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeContext(t.Context(), ln) }()
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ServeContext: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("HTTP server did not stop after context cancellation")
		}
	})

	c := client.New(client.WithTimeout(5 * time.Second))
	var got reply
	if _, err := client.GetInto(t.Context(), c, "http://"+ln.Addr().String()+"/hello", &got); err != nil {
		t.Fatal(err)
	}
	if got.Message != "hello" {
		t.Errorf("message = %q, want hello", got.Message)
	}
}
