# Logging

**English** | [简体中文](zh-CN/logging.md) | [Documentation](README.md)

[Source](../log/) · `github.com/sofiworker/keel/log`

Structured logging based on Zap.

## Features

- JSON/console encoding
- File output with rotation (lumberjack)
- Atomic global reconfiguration
- Trace context fields (via optional extractor)

## Quick Start

```go
import "github.com/sofiworker/keel/log"

log.Info("message", "key", "value")
```

## Configure

```go
err := log.Configure(
	log.WithLevel(log.InfoLevel),
	log.WithEncoding(log.JSONEncoding),
	log.WithOutputPaths("/var/log/app.log"),
	log.WithRotation(100, 30, 7, true, true),
	log.WithInitialFields(map[string]interface{}{"service": "api"}),
	log.WithTimeFormat("2006-01-02 15:04:05.000"),
)
if err != nil {
	// handle error
}
```

## Structured and Context Logging

```go
log.Info("user login", "user_id", 123, "ip", "192.168.1.1")
log.InfoContext(ctx, "request done", "path", "/v1/items")
log.InfofContext(ctx, "user %s", "alice") // formatted + context
```

Trace fields are injected via an optional extractor (the core does not depend on OpenTelemetry):

```go
log.Configure(log.WithTraceExtractor(func(ctx context.Context) (traceID, spanID string) {
	sc := trace.SpanContextFromContext(ctx)
	return sc.TraceID().String(), sc.SpanID().String()
}))
```

## Error Handling

Invalid structured fields record an error field: `ErrInvalidKeyValuePairs` (odd args) and `ErrKeyNotString`.

## Flush

```go
_ = log.Sync()
```
