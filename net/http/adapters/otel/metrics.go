package httpotel

import (
	"context"
	"fmt"
	"time"

	keelhttp "github.com/sofiworker/keel/net/http"
	"github.com/sofiworker/keel/net/http/wire"
	keelotel "github.com/sofiworker/keel/otel"
)

// 指标名（OTel 语义约定）。
// Metric names (OTel semantic conventions).
const (
	MetricRequestDuration = "http.server.request.duration"
	MetricActiveRequests  = "http.server.active_requests"
	MetricRequestBody     = "http.server.request.body.size"
	MetricResponseBody    = "http.server.response.body.size"
)

// Metrics 返回指标中间件。属性仅含 method、route、status_code（低基数）；未匹配路由不带 http.route。
// 活跃请求数用 UpDownCounter 的 +1/-1 表示。指标在初始化阶段创建；meter 为 nil 时透传。
// Metrics returns a metrics middleware. Attributes are limited to method, route and
// status_code (low cardinality); unmatched routes omit http.route. Active requests use a
// UpDownCounter with +1/-1. Instruments are created before serving; a nil meter
// passes through.
func Metrics(meter keelotel.Meter, opts ...Option) (keelhttp.Middleware, error) {
	c := newConfig(opts)
	if meter == nil {
		return func(next keelhttp.Handler) keelhttp.Handler { return next }, nil
	}
	attrs := keelotel.WithAttributeKeys(AttrMethod, AttrRoute, AttrStatusCode)
	duration, err := meter.Histogram(MetricRequestDuration, keelotel.WithUnit("s"), attrs)
	if err != nil {
		return nil, fmt.Errorf("httpotel: create request duration: %w", err)
	}
	var active keelotel.UpDownCounter
	if c.activeReqs {
		active, err = meter.UpDownCounter(MetricActiveRequests, keelotel.WithAttributeKeys(AttrMethod, AttrRoute))
		if err != nil {
			return nil, fmt.Errorf("httpotel: create active requests: %w", err)
		}
	}
	var reqBody, respBody keelotel.Histogram
	if c.bodySizes {
		reqBody, err = meter.Histogram(MetricRequestBody, keelotel.WithUnit("By"), attrs)
		if err != nil {
			return nil, fmt.Errorf("httpotel: create request body size: %w", err)
		}
		respBody, err = meter.Histogram(MetricResponseBody, keelotel.WithUnit("By"), attrs)
		if err != nil {
			return nil, fmt.Errorf("httpotel: create response body size: %w", err)
		}
	}
	return func(next keelhttp.Handler) keelhttp.Handler {
		return func(ctx context.Context, req *keelhttp.Request, resp *keelhttp.Response) (err error) {
			base := []keelotel.KeyValue{keelotel.KV(AttrMethod, wire.LogToken(req.Raw.Method))}
			if route := req.Route(); route != "" {
				base = append(base, keelotel.KV(AttrRoute, route))
			}
			if active != nil {
				active.Add(ctx, 1, base...)
			}
			start := time.Now()
			defer resp.OnFinish(func() {
				if active != nil {
					defer active.Add(ctx, -1, base...)
				}

				attrs := append(base[:len(base):len(base)],
					keelotel.KV(AttrStatusCode, int64(keelhttp.FinalStatus(resp, err))))
				duration.Record(ctx, time.Since(start).Seconds(), attrs...)
				if reqBody != nil && req.Raw.ContentLength >= 0 {
					reqBody.Record(ctx, float64(req.Raw.ContentLength), attrs...)
				}
				if respBody != nil {
					respBody.Record(ctx, float64(resp.Size()), attrs...)
				}
			})
			return next(ctx, req, resp)
		}
	}, nil
}
