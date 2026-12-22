# Errors

**English** | [简体中文](zh-CN/errors.md) | [Documentation](README.md)

[Source](../err/) · `github.com/sofiworker/keel/err`

Error wrapping, matching, multi-error traversal, and standard library error helpers.

`err` follows Go's standard error tree model: Go 1.13 `Unwrap`/`errors.Is`/`errors.As`/`%w` and Go 1.20 multi-error trees via `errors.Join`.

It adds a small application error type plus helpers for common standard library shapes such as `net.Error` and context cancellation.

## Wrapping

```go
err := err.Wrap(
	cause,
	"query user",
	err.WithCode("db.query"),
	err.WithKind(err.KindUnavailable),
	err.WithOp("user.lookup"),
	err.WithMeta("user_id", 42),
)

if err.IsCode(err, "db.query") {
	// handle database query failure
}
```

## Multi Error

```go
err := err.NewMulti("validate config", errA, errB, errC)

if err.IsKind(err, err.KindInvalid) {
	// at least one child is invalid
}

for _, leaf := range err.Flatten(err) {
	_ = leaf
}
```

## Standard Library Helpers

```go
if err.IsTimeout(err) {
	// handles context deadline, os timeout, net.Error timeout
}

if dnsErr, ok := err.AsDNSError(err); ok {
	_ = dnsErr.Name
}

if err.IsClosed(err) {
	// handles net.ErrClosed, os.ErrClosed, fs.ErrClosed, io.ErrClosedPipe
}
```
