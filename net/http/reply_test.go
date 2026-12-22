package http

import (
	"bytes"
	"errors"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReply_BasicFields(t *testing.T) {
	reply := Reply[string]{
		Body:   "test body",
		Status: stdhttp.StatusCreated,
		Headers: stdhttp.Header{
			"X-Custom-Header": []string{"custom-value"},
		},
		Cookies: []*stdhttp.Cookie{
			{Name: "session", Value: "abc123", Path: "/"},
		},
	}

	if reply.Body != "test body" {
		t.Errorf("Reply.Body = %q, want %q", reply.Body, "test body")
	}
	if reply.Status != stdhttp.StatusCreated {
		t.Errorf("Reply.Status = %d, want %d", reply.Status, stdhttp.StatusCreated)
	}
	if reply.Headers.Get("X-Custom-Header") != "custom-value" {
		t.Errorf("Reply.Headers incorrect")
	}
	if len(reply.Cookies) != 1 || reply.Cookies[0].Name != "session" {
		t.Errorf("Reply.Cookies incorrect")
	}
}

func TestFileReply_ServeFile_FromPath(t *testing.T) {
	// 创建临时文件
	// Create temporary file
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "test.txt")
	content := []byte("test file content")
	if err := os.WriteFile(tmpFile, content, 0644); err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	fileReply := FileReply{
		Path:        tmpFile,
		ContentType: "text/plain",
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	if err := fileReply.ServeFile(resp, httpReq); err != nil {
		t.Fatalf("ServeFile() error = %v", err)
	}

	if rec.Code != stdhttp.StatusOK {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusOK)
	}

	if got := rec.Body.String(); got != string(content) {
		t.Errorf("Response body = %q, want %q", got, string(content))
	}

	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/plain")
	}
}

func TestFileReply_ServeFile_FromReader(t *testing.T) {
	content := []byte("reader content")
	reader := bytes.NewReader(content)

	fileReply := FileReply{
		Reader:      reader,
		Name:        "test.txt",
		ContentType: "text/plain",
		Size:        int64(len(content)),
		ModTime:     time.Now(),
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	if err := fileReply.ServeFile(resp, httpReq); err != nil {
		t.Fatalf("ServeFile() error = %v", err)
	}

	if rec.Code != stdhttp.StatusOK {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusOK)
	}

	if got := rec.Body.String(); got != string(content) {
		t.Errorf("Response body = %q, want %q", got, string(content))
	}
}

func TestFileReply_ServeFile_Attachment(t *testing.T) {
	content := []byte("download me")
	reader := bytes.NewReader(content)

	fileReply := FileReply{
		Reader:     reader,
		Name:       "download.txt",
		Size:       int64(len(content)),
		ModTime:    time.Now(),
		Attachment: true,
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/download", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	if err := fileReply.ServeFile(resp, httpReq); err != nil {
		t.Fatalf("ServeFile() error = %v", err)
	}

	disposition := rec.Header().Get("Content-Disposition")
	if !strings.Contains(disposition, "attachment") {
		t.Errorf("Content-Disposition = %q, want to contain 'attachment'", disposition)
	}
	if !strings.Contains(disposition, "download.txt") {
		t.Errorf("Content-Disposition = %q, want to contain 'download.txt'", disposition)
	}
}

func TestFileReply_ServeFile_NotFound(t *testing.T) {
	fileReply := FileReply{
		Path: "/nonexistent/file.txt",
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	err := fileReply.ServeFile(resp, httpReq)
	if err == nil {
		t.Fatal("ServeFile() expected error, got nil")
	}

	var httpErr HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected HTTPError, got %T", err)
	}
	if httpErr.Status != stdhttp.StatusNotFound {
		t.Errorf("HTTPError.Status = %d, want %d", httpErr.Status, stdhttp.StatusNotFound)
	}
}

func TestFileReply_ServeFile_NoPathNoReader(t *testing.T) {
	fileReply := FileReply{}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/file", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	err := fileReply.ServeFile(resp, httpReq)
	if err == nil {
		t.Fatal("ServeFile() expected error, got nil")
	}

	var httpErr HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected HTTPError, got %T", err)
	}
	if httpErr.Status != stdhttp.StatusBadRequest {
		t.Errorf("HTTPError.Status = %d, want %d", httpErr.Status, stdhttp.StatusBadRequest)
	}
}

func TestStreamReply_Stream(t *testing.T) {
	streamReply := StreamReply{
		ContentType: "text/event-stream",
		Writer: func(w io.Writer) error {
			_, err := w.Write([]byte("data: test\n\n"))
			return err
		},
	}

	rec := httptest.NewRecorder()
	resp := &Response{Writer: rec}

	if err := streamReply.Stream(resp); err != nil {
		t.Fatalf("Stream() error = %v", err)
	}

	if rec.Code != stdhttp.StatusOK {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusOK)
	}

	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/event-stream")
	}

	if got := rec.Body.String(); got != "data: test\n\n" {
		t.Errorf("Response body = %q, want %q", got, "data: test\\n\\n")
	}
}

func TestStreamReply_Stream_DefaultContentType(t *testing.T) {
	streamReply := StreamReply{
		Writer: func(w io.Writer) error {
			_, err := w.Write([]byte("plain text"))
			return err
		},
	}

	rec := httptest.NewRecorder()
	resp := &Response{Writer: rec}

	if err := streamReply.Stream(resp); err != nil {
		t.Fatalf("Stream() error = %v", err)
	}

	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/plain; charset=utf-8")
	}
}

func TestRedirectReply_Redirect(t *testing.T) {
	redirectReply := RedirectReply{
		URL:    "/new-location",
		Status: stdhttp.StatusMovedPermanently,
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/old-location", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	redirectReply.Redirect(resp, httpReq)

	if rec.Code != stdhttp.StatusMovedPermanently {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusMovedPermanently)
	}

	if loc := rec.Header().Get("Location"); loc != "/new-location" {
		t.Errorf("Location header = %q, want %q", loc, "/new-location")
	}
}

func TestRedirectReply_Redirect_DefaultStatus(t *testing.T) {
	redirectReply := RedirectReply{
		URL: "/new-location",
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/old-location", nil)

	resp := &Response{Writer: rec}
	httpReq := &Request{Raw: req}

	redirectReply.Redirect(resp, httpReq)

	if rec.Code != stdhttp.StatusFound {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusFound)
	}
}

func TestNoContentReply_WriteNoContent(t *testing.T) {
	noContentReply := NoContentReply{}

	rec := httptest.NewRecorder()
	resp := &Response{Writer: rec}

	noContentReply.WriteNoContent(resp)

	if rec.Code != stdhttp.StatusNoContent {
		t.Errorf("Response status = %d, want %d", rec.Code, stdhttp.StatusNoContent)
	}

	if rec.Body.Len() != 0 {
		t.Errorf("Response body length = %d, want 0", rec.Body.Len())
	}
}
