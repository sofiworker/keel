package core2

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAuthenticators(t *testing.T) {
	ctx := context.Background()

	t.Run("NoAuth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat", nil)
		if err := (NoAuth{}).Authenticate(ctx, req); err != nil {
			t.Fatal(err)
		}
		if len(req.Header) != 0 {
			t.Fatalf("expected no headers, got %v", req.Header)
		}
	})

	t.Run("BearerAuth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat", nil)
		auth := NewBearerAuth(StaticSecret("sk-test-123"))
		if err := auth.Authenticate(ctx, req); err != nil {
			t.Fatal(err)
		}
		if got := req.Header.Get("Authorization"); got != "Bearer sk-test-123" {
			t.Fatalf("unexpected Authorization header: %q", got)
		}
	})

	t.Run("APIKeyCustomHeader", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/messages", nil)
		auth := NewAPIKeyAuth("x-api-key", StaticSecret("ant-key"))
		if err := auth.Authenticate(ctx, req); err != nil {
			t.Fatal(err)
		}
		if got := req.Header.Get("x-api-key"); got != "ant-key" {
			t.Fatalf("unexpected x-api-key header: %q", got)
		}
	})

	t.Run("BasicAuth", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat", nil)
		auth := NewBasicAuth("alice", "s3cr3t")
		if err := auth.Authenticate(ctx, req); err != nil {
			t.Fatal(err)
		}
		user, pass, ok := req.BasicAuth()
		if !ok || user != "alice" || pass != "s3cr3t" {
			t.Fatalf("unexpected basic auth: ok=%v user=%q pass=%q", ok, user, pass)
		}
	})

	t.Run("InvalidInputsAndConfigs", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
		if err := (NoAuth{}).Authenticate(ctx, nil); !errors.Is(err, ErrInput) {
			t.Fatalf("expected ErrInput, got %v", err)
		}
		if err := (APIKeyAuth{}).Authenticate(ctx, req); !errors.Is(err, ErrConfig) {
			t.Fatalf("expected ErrConfig, got %v", err)
		}
		if err := NewBearerAuth(StaticSecret("")).Authenticate(ctx, req); !errors.Is(err, ErrConfig) {
			t.Fatalf("expected ErrConfig for empty secret, got %v", err)
		}
		if err := NewBasicAuth("", "pass").Authenticate(ctx, req); !errors.Is(err, ErrConfig) {
			t.Fatalf("expected ErrConfig for empty username, got %v", err)
		}
	})
}

func TestCachedTokenAuthAndRoundTripper(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	var issued atomic.Int32

	auth := NewTokenAuth(TokenSourceFunc(func(context.Context) (AuthToken, error) {
		n := issued.Add(1)
		return AuthToken{
			Value:     "tok-" + string(rune('0'+n)),
			ExpiresAt: now.Add(2 * time.Minute),
		}, nil
	}))
	auth.Now = func() time.Time { return now }

	var seenAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := NewAuthHTTPClient(server.Client(), auth)
	origReq, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := client.Do(origReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seenAuth != "Bearer tok-1" {
		t.Fatalf("unexpected token: %q", seenAuth)
	}
	if origReq.Header.Get("Authorization") != "" {
		t.Fatal("round tripper mutated original request headers")
	}

	// Still within validity window -> cached token reused.
	now = now.Add(30 * time.Second)
	resp, err = client.Do(origReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if issued.Load() != 1 || seenAuth != "Bearer tok-1" {
		t.Fatalf("expected cached token, issued=%d seen=%q", issued.Load(), seenAuth)
	}

	// Within RefreshSkew -> refreshes automatically.
	now = now.Add(70 * time.Second)
	resp, err = client.Do(origReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if issued.Load() != 2 || seenAuth != "Bearer tok-2" {
		t.Fatalf("expected refreshed token, issued=%d seen=%q", issued.Load(), seenAuth)
	}

	// Explicit invalidation forces refresh.
	auth.Invalidate()
	resp, err = client.Do(origReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if issued.Load() != 3 || seenAuth != "Bearer tok-3" {
		t.Fatalf("expected invalidated token refresh, issued=%d seen=%q", issued.Load(), seenAuth)
	}
}
