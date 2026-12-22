package http

import (
	"bufio"
	"errors"
	"net"
	stdhttp "net/http"
)

// Response 封装 HTTP 响应写入。它本身实现 stdhttp.ResponseWriter，并通过 Unwrap 暴露底层写入器，
// 因此可以交给 stdhttp.NewResponseController 使用 Flush、Hijack、SetWriteDeadline 等能力。
// Response wraps HTTP response writing. It implements stdhttp.ResponseWriter and exposes the
// underlying writer via Unwrap, so stdhttp.NewResponseController can Flush, Hijack,
// SetWriteDeadline, etc.
type Response struct {
	// Writer 是底层的 stdhttp.ResponseWriter。中间件可以替换它（如压缩），替换后的写入器应实现
	// Unwrap 以保留 Flush/Hijack 能力。
	// Writer is the underlying stdhttp.ResponseWriter. Middleware may replace it (e.g. for
	// compression); a replacement should implement Unwrap to keep Flush/Hijack available.
	Writer stdhttp.ResponseWriter

	// lifecycle is owned by ServeHTTP. Standalone responses have no lifecycle.
	lifecycle *responseLifecycle

	// statusCode 记录已写入的状态码（用于日志）
	// statusCode records the written status code (for logging)
	statusCode int

	// size 是已写入的响应体字节数
	// size is the number of body bytes written
	size int64

	// written 标记是否已写入响应（防止重复写入）
	// written marks whether the response has been written (to prevent duplicate writes)
	written bool

	// hijacked 标记连接已被接管
	// hijacked marks that the connection was hijacked
	hijacked bool
}

// responseLifecycle keeps the original server context and completion callbacks
// together for the lifetime of one request.
type responseLifecycle struct {
	request  *stdhttp.Request
	after    []func()
	finished bool
}

// 编译期断言 *Response 满足 stdhttp.ResponseWriter。
// Compile-time assertion that *Response satisfies stdhttp.ResponseWriter.
var (
	_ stdhttp.ResponseWriter = (*Response)(nil)
	_ stdhttp.Flusher        = (*Response)(nil)
	_ stdhttp.Hijacker       = (*Response)(nil)
)

// WriteHeader 透传临时的 1xx，101 和最终状态码只写一次。
// WriteHeader forwards interim 1xx responses. A 101 or a final status commits once.
func (r *Response) WriteHeader(code int) {
	if r.written {
		return
	}
	if code >= 100 && code < 200 && code != stdhttp.StatusSwitchingProtocols {
		r.Writer.WriteHeader(code)
		return
	}
	r.statusCode = code
	r.Writer.WriteHeader(code)
	r.written = true
}

// Write 写入响应体。未显式写状态码时先写 200。
// Write writes the response body, writing 200 first if no status was written.
func (r *Response) Write(data []byte) (int, error) {
	if !r.written {
		r.WriteHeader(stdhttp.StatusOK)
	}
	n, err := r.Writer.Write(data)
	r.size += int64(n)
	return n, err
}

// Header 返回响应头。
// Header returns the response headers.
func (r *Response) Header() stdhttp.Header {
	return r.Writer.Header()
}

// StatusCode 返回已写入的状态码；尚未写入时返回 200。
// StatusCode returns the written status code, or 200 when nothing was written yet.
func (r *Response) StatusCode() int {
	if r.statusCode == 0 {
		return stdhttp.StatusOK
	}
	return r.statusCode
}

// Written 报告状态码是否已写出。写出后不能再修改状态码和响应头。
// Written reports whether the status has been sent; headers and status are fixed afterwards.
func (r *Response) Written() bool {
	return r.written
}

// Size 返回已写入的响应体字节数。
// Size returns the number of body bytes written.
func (r *Response) Size() int64 {
	return r.size
}

// Unwrap 返回底层写入器，供 stdhttp.NewResponseController 使用。
// Unwrap returns the underlying writer for stdhttp.NewResponseController.
func (r *Response) Unwrap() stdhttp.ResponseWriter {
	return r.Writer
}

// FlushError 立即把已缓冲的数据发送给客户端；底层不支持时返回 stdhttp.ErrNotSupported。
// 未写状态码时先写 200。签名与 stdhttp.ResponseController 识别的 FlushError 一致。
// FlushError sends buffered data to the client immediately, returning
// stdhttp.ErrNotSupported when the underlying writer cannot flush. Writes 200 first if no
// status was written. The signature matches the FlushError recognized by
// stdhttp.ResponseController.
func (r *Response) FlushError() error {
	if !r.written {
		r.WriteHeader(stdhttp.StatusOK)
	}
	return stdhttp.NewResponseController(r.Writer).Flush()
}

// Flush 实现 stdhttp.Flusher；需要感知失败时使用 FlushError。
// Flush implements stdhttp.Flusher; use FlushError to observe failures.
func (r *Response) Flush() {
	_ = r.FlushError()
}

// Hijack 接管底层连接（WebSocket 等协议升级使用），并把响应标记为已提交，使之后的错误不会再
// 尝试写响应。底层不支持时返回 stdhttp.ErrNotSupported。
// Hijack takes over the underlying connection (used by WebSocket and other upgrades) and
// marks the response committed, so later errors never try to write to it. Returns
// stdhttp.ErrNotSupported when the underlying writer cannot hijack.
func (r *Response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := stdhttp.NewResponseController(r.Writer).Hijack()
	if err == nil {
		r.written = true
		r.hijacked = true
		if r.statusCode == 0 {
			r.statusCode = stdhttp.StatusSwitchingProtocols
		}
	}
	return conn, brw, err
}

// Hijacked 报告连接是否已被接管。
// Hijacked reports whether the connection has been hijacked.
func (r *Response) Hijacked() bool {
	return r.hijacked
}

// OnFinish 注册同步回调，在 Server 的错误处理器和响应中间件完成后、请求对象回收前执行。
// 手动创建的 Response 没有服务器管理生命周期，会立即执行回调。中间件可用 defer r.OnFinish(fn)。
// OnFinish runs fn after response middleware and the server error handler finish,
// before the request is recycled. A standalone Response runs fn immediately.
// Middleware can use defer r.OnFinish(fn) to support both forms.
func (r *Response) OnFinish(fn func()) {
	if fn == nil {
		return
	}
	if r.lifecycle == nil || r.lifecycle.finished {
		fn()
		return
	}
	r.lifecycle.after = append(r.lifecycle.after, fn)
}

func (l *responseLifecycle) finish() {
	l.finished = true
	// Defer in reverse so one panicking callback cannot skip cleanup by others.
	for i := len(l.after) - 1; i > 0; i-- {
		defer l.after[i]()
	}
	l.after[0]()
}

// discardBuffered lets recovery replace a response only while its final status
// and body are still held by the current writer.
func (r *Response) discardBuffered() {
	if r.hijacked || !r.written {
		return
	}
	w, ok := r.Writer.(interface{ discardBuffered() bool })
	if !ok || !w.discardBuffered() {
		return
	}
	r.written, r.statusCode, r.size = false, 0, 0
	h := r.Header()
	for _, key := range []string{"Content-Length", "Content-Encoding", "Content-Range", "Content-Type", "Etag"} {
		h.Del(key)
	}
}

// Preserve a handler error's identity when flushing succeeds or repeats it.
func joinWriteError(err, writeErr error) error {
	if writeErr == nil || errors.Is(err, writeErr) {
		return err
	}
	if err == nil {
		return writeErr
	}
	return errors.Join(err, writeErr)
}
