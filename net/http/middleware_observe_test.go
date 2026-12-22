package http

import (
	"bytes"
	"context"
	"errors"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestResp() *Response { return &Response{Writer: httptest.NewRecorder()} }

func newTestReq() *stdhttp.Request { return httptest.NewRequest(stdhttp.MethodGet, "/t", nil) }

func TestObserve(t *testing.T) {
	tests := []struct {
		name       string
		h          Handler
		wantStatus int
		wantErr    bool
	}{
		{"ok", func(_ context.Context, _ *Request, resp *Response) error {
			_, _ = resp.Write([]byte("hello"))
			return nil
		}, 200, false},
		{"error unwritten", func(context.Context, *Request, *Response) error { return ErrForbidden }, 403, true},
		{"error written", func(_ context.Context, _ *Request, resp *Response) error {
			resp.WriteHeader(201)
			return ErrForbidden
		}, 201, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var info RequestInfo
			rec := ridServe(t, Observe(func(i RequestInfo) { info = i }), tt.h, nil)
			if info.Status != tt.wantStatus || info.BytesWritten != int64(rec.Body.Len()) || (info.Err != nil) != tt.wantErr {
				t.Fatalf("info: %+v", info)
			}
			if info.Method != "GET" || info.Path != "/t" || info.Route != "/t" {
				t.Fatalf("info: %+v", info)
			}
		})
	}
}

func TestObserveUnmatchedAndNil(t *testing.T) {
	s := NewServer()
	var info RequestInfo
	s.Use(Observe(func(i RequestInfo) { info = i }))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(stdhttp.MethodGet, "/nope", nil))
	if info.Route != "" || info.Status != 404 {
		t.Fatalf("info: %+v", info)
	}
	called := false
	h := Observe(nil)(func(context.Context, *Request, *Response) error { called = true; return nil })
	_ = h(context.Background(), &Request{Raw: newTestReq()}, newTestResp())
	if !called {
		t.Fatal("nil observe must pass through")
	}
}

func TestLoggerStatusOnError(t *testing.T) {
	var buf bytes.Buffer
	w := ridServe(t, AccessLogWithWriter(&buf), func(context.Context, *Request, *Response) error { return ErrForbidden }, nil)
	if w.Code != 403 || !strings.Contains(buf.String(), "403") {
		t.Fatalf("code %d log %q", w.Code, buf.String())
	}
}

func TestFinalResponseAfterErrorHandler(t *testing.T) {
	for _, tc := range []struct {
		name string
		mw   []Middleware
	}{
		{"id", []Middleware{RequestID()}},
		{"timeout-outer", []Middleware{Timeout(time.Second), RequestID()}},
		{"id-outer", []Middleware{RequestID(), Timeout(time.Second)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var info RequestInfo
			var logStatus int
			var logBytes int64
			s := NewServer(WithErrorHandler(func(ctx context.Context, req *Request, resp *Response, _ error) {
				if RequestIDFrom(ctx) != "r42" || ctx != req.Context() || ctx.Err() != nil {
					t.Errorf("error handler context = %v, req context = %v", ctx, req.Context())
				}
				resp.WriteHeader(stdhttp.StatusUnprocessableEntity)
				_, _ = resp.Write([]byte("invalid"))
			}))
			s.Use(Observe(func(i RequestInfo) { info = i }), AccessLogWithConfig(AccessLogConfig{
				Output: io.Discard,
				Formatter: func(p AccessLogParams) string {
					logStatus, logBytes = p.StatusCode, p.BodySize
					return ""
				},
			})).Use(tc.mw...)
			cause := errors.New("validation failed")
			if err := s.Register(Raw("GET", "/", func(context.Context, *Request, *Response) error { return cause })); err != nil {
				t.Fatal(err)
			}
			rec := coreDo(s, "GET", "/", "", HeaderRequestID, "r42")
			if rec.Code != 422 || info.Status != rec.Code || info.BytesWritten != int64(rec.Body.Len()) || info.Err != cause ||
				logStatus != rec.Code || logBytes != info.BytesWritten {
				t.Fatalf("code = %d, observation = %+v, log = %d/%d", rec.Code, info, logStatus, logBytes)
			}
		})
	}
}

func TestOnFinishStandaloneAndManaged(t *testing.T) {
	var info RequestInfo
	h := Observe(func(i RequestInfo) { info = i })(func(context.Context, *Request, *Response) error { return ErrForbidden })
	if err := h(t.Context(), &Request{Raw: newTestReq()}, newTestResp()); !errors.Is(err, ErrForbidden) || info.Status != 403 {
		t.Fatalf("standalone observation = %+v, err = %v", info, err)
	}
	var order []string
	s := coreNewServer(t, nil, Raw("GET", "/", func(_ context.Context, _ *Request, resp *Response) error {
		resp.OnFinish(nil)
		resp.OnFinish(func() { order = append(order, "first") })
		resp.OnFinish(func() { order = append(order, "second") })
		order = append(order, "handler")
		return nil
	}))
	for range 10 {
		order = order[:0]
		coreDo(s, "GET", "/", "")
		coreDo(s, "GET", "/other", "")
		if got := strings.Join(order, ","); got != "handler,first,second" {
			t.Fatalf("callback order = %q", got)
		}
	}
}

func TestObserveFinalETagStatus(t *testing.T) {
	var info RequestInfo
	s := coreNewServer(t, nil, Raw("GET", "/", coreText("body")))
	s.Use(ETag(), Observe(func(i RequestInfo) { info = i }))
	rec := coreDo(s, "GET", "/", "", "If-None-Match", "*")
	if rec.Code != stdhttp.StatusNotModified || info.Status != rec.Code || info.BytesWritten != 0 {
		t.Fatalf("conditional response = %d, observation = %+v", rec.Code, info)
	}
}
