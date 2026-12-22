package http

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type failingBufferWriter struct {
	*httptest.ResponseRecorder
	writes int
	failAt int
}

func (w *failingBufferWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes >= w.failAt {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}

func TestBufferedWriteFailures(t *testing.T) {
	cause := errors.New("handler error")
	for _, tc := range []struct {
		name       string
		mw         Middleware
		failAt     int
		handlerErr error
	}{
		{"gzip-buffer", Gzip(), 1, nil},
		{"gzip-header", Gzip(WithGzipMinSize(1)), 1, nil},
		{"gzip-trailer", Gzip(WithGzipMinSize(1)), 2, nil},
		{"etag-buffer", ETag(), 1, nil},
		{"etag-overflow", ETag(WithETagMaxBytes(4)), 1, nil},
		{"gzip-and-handler", Gzip(), 1, cause},
		{"etag-and-handler", ETag(), 1, cause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var observed RequestInfo
			logger, logs := coreNewLogger()
			s := coreNewServer(t, []ServerOption{WithErrorLog(logger)}, Raw("GET", "/", func(_ context.Context, _ *Request, resp *Response) error {
				for _, piece := range []string{"one", "two"} {
					if _, err := io.WriteString(resp, piece); err != nil {
						return err
					}
				}
				return tc.handlerErr
			}))
			s.Use(Observe(func(i RequestInfo) { observed = i }), tc.mw)
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			w := &failingBufferWriter{ResponseRecorder: httptest.NewRecorder(), failAt: tc.failAt}
			s.ServeHTTP(w, req)
			if w.writes != tc.failAt || !errors.Is(observed.Err, io.ErrClosedPipe) || !strings.Contains(logs.String(), io.ErrClosedPipe.Error()) {
				t.Fatalf("writes = %d, err = %v, log = %q", w.writes, observed.Err, logs.String())
			}
			if tc.handlerErr != nil && !errors.Is(observed.Err, cause) {
				t.Fatal("lost handler error")
			}
			if tc.handlerErr == nil && observed.Err != io.ErrClosedPipe {
				t.Errorf("duplicate write error: %v", observed.Err)
			}
		})
	}
}

func TestRecoveryDiscardsOnlyUnsentBuffers(t *testing.T) {
	recoverer := RecoveryWithWriter(io.Discard)
	for _, tc := range []struct {
		name    string
		chain   []Middleware
		flushed bool
	}{
		{"etag", []Middleware{recoverer, ETag()}, false},
		{"gzip", []Middleware{recoverer, Gzip()}, false},
		{"nested", []Middleware{recoverer, Gzip(), ETag()}, false},
		{"inner-recovery-etag", []Middleware{ETag(), recoverer}, false},
		{"inner-recovery-gzip", []Middleware{Gzip(), recoverer}, false},
		{"flushed-etag", []Middleware{recoverer, ETag()}, true},
		{"flushed-gzip", []Middleware{recoverer, Gzip()}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := coreNewServer(t, nil, Raw("GET", "/", func(_ context.Context, _ *Request, resp *Response) error {
				_, _ = io.WriteString(resp, "partial")
				if tc.flushed {
					resp.Flush()
				} else {
					resp.Header().Set("Content-Length", "7")
				}
				panic("boom")
			}))
			s.Use(tc.chain...)
			rec := coreDo(s, "GET", "/", "", "Accept-Encoding", "gzip")
			if tc.flushed {
				got := rec.Body.String()
				if rec.Header().Get("Content-Encoding") == "gzip" {
					got = gzBody(t, rec)
				}
				if rec.Code != 200 || got != "partial" {
					t.Fatalf("code = %d, body = %q", rec.Code, got)
				}
				return
			}
			if rec.Code != 500 || strings.Contains(rec.Body.String(), "partial") || rec.Header().Get("Content-Length") == "7" ||
				coreErrBody(t, rec).Status != 500 {
				t.Fatalf("status = %d, headers = %v, body = %q", rec.Code, rec.Header(), rec.Body.String())
			}
		})
	}
}
