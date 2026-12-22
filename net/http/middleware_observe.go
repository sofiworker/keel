package http

import (
	"context"
	"time"

	"github.com/sofiworker/keel/net/http/wire"
)

// RequestInfo 是 Observe 回调收到的请求观测数据。
// RequestInfo is the observation data handed to the Observe callback.
type RequestInfo struct {
	// Method 是 HTTP 方法（已净化）。
	// Method is the HTTP method (sanitized).
	Method string
	// Route 是匹配到的路由模板，未匹配为空。指标应按 Route 聚合，不要按 Path，避免基数爆炸。
	// Route is the matched route template, empty if unmatched. Aggregate metrics by Route,
	// not Path, to avoid cardinality explosion.
	Route string
	// Path 是请求路径（已净化）。
	// Path is the request path (sanitized).
	Path string
	// Status 是最终响应状态码。
	// Status is the final response status.
	Status int
	// Latency 是处理耗时。
	// Latency is the processing latency.
	Latency time.Duration
	// BytesWritten 是已写出的响应体字节数。
	// BytesWritten is the number of response body bytes written.
	BytesWritten int64
	// Err 是 next 返回的错误。
	// Err is the error returned by next.
	Err error
}

// FinalStatus 返回最终状态。错误处理器尚未执行且未提交响应时，按错误推断状态。
// FinalStatus reports the actual status after completion. Before the error handler
// runs, an unwritten response's status is inferred from the error.
func FinalStatus(resp *Response, err error) int {
	if err != nil && !resp.Written() && (resp.lifecycle == nil || !resp.lifecycle.finished) {
		return StatusFromError(err)
	}
	return resp.StatusCode()
}

// Observe 返回在每个请求结束后调用 fn 的观测中间件；fn 为 nil 时透传。
// Observe returns a middleware calling fn after every request; a nil fn passes through.
func Observe(fn func(RequestInfo)) Middleware {
	return func(next Handler) Handler {
		if fn == nil {
			return next
		}
		return func(ctx context.Context, req *Request, resp *Response) (err error) {
			start := time.Now()
			defer resp.OnFinish(func() {
				fn(RequestInfo{
					Method:       wire.LogToken(req.Raw.Method),
					Route:        req.Route(),
					Path:         wire.LogToken(req.Raw.URL.Path),
					Status:       FinalStatus(resp, err),
					Latency:      time.Since(start),
					BytesWritten: resp.Size(),
					Err:          err,
				})
			})
			return next(ctx, req, resp)
		}
	}
}
