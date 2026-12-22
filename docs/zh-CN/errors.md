# 错误处理

[English](../errors.md) | **简体中文** | [文档目录](README.md)

[源码](../../err/) · `github.com/sofiworker/keel/err`

错误包装、匹配、多错误遍历，以及标准库错误形状的辅助函数。

`err` 遵循 Go 的标准错误树模型：Go 1.13 的 `Unwrap`/`errors.Is`/`errors.As`/`%w`，以及 Go 1.20 的 `Unwrap() []error` 与 `errors.Join`。

在标准库之上，`err` 提供一个小型业务错误类型和常见标准库形状的便捷判断（`net.Error`、`net.OpError`、`os.PathError`、context 取消等）。

## 包装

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
	// 处理数据库查询失败
}
```

## 多错误

```go
err := err.NewMulti("validate config", errA, errB, errC)

if err.IsKind(err, err.KindInvalid) {
	// 至少一个子错误为 invalid
}

for _, leaf := range err.Flatten(err) {
	_ = leaf
}
```

## 标准库辅助

```go
if err.IsTimeout(err) {
	// 覆盖 context deadline、os timeout、net.Error timeout
}

if dnsErr, ok := err.AsDNSError(err); ok {
	_ = dnsErr.Name
}

if err.IsClosed(err) {
	// 覆盖 net.ErrClosed、os.ErrClosed、fs.ErrClosed、io.ErrClosedPipe
}
```
