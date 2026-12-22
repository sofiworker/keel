# 重试

[English](../retry.md) | **简体中文** | [文档目录](README.md)

[源码](../../retry/) · `github.com/sofiworker/keel/retry`

`retry` 为 Go 应用提供完整且灵活的重试机制：多种重试策略、可配置退避算法、抖动选项与回调钩子。

## 特性

- 多种重试策略（指数、线性、固定、随机）
- 可配置退避乘数
- 抖动支持（full、equal、decorrelated）
- 感知 context 取消
- 可自定义重试条件
- 回调钩子（重试前、成功后、最终失败）
- 详细的结果统计与上报
- 超时支持

## 安装

```bash
go get github.com/sofiworker/keel/retry
```

## 用法

### 基础用法

```go
result := retry.DoWithDefault(context.Background(), func() error {
	// 你的操作
	return nil // 或返回 error 触发重试
})

if result.Success {
	fmt.Printf("Operation succeeded after %d attempts\n", result.Attempts)
} else {
	fmt.Printf("Operation failed: %v\n", result.Error)
}
```

### 自定义配置

```go
options := retry.NewErrorHandlingOptions(
	retry.WithMaxRetries(5),
	retry.WithRetryDelay(1*time.Second),
	retry.WithMaxRetryDelay(30*time.Second),
	retry.WithRetryStrategy(retry.RetryStrategyExponential),
	retry.WithBackoffMultiplier(2.0),
	retry.WithJitter(retry.JitterEqual, 0.1),
	retry.WithShouldRetry(func(err error) bool {
		return err != nil && strings.Contains(err.Error(), "temporary")
	}),
)

result := retry.Do(context.Background(), func() error { return nil }, options)
```

### context 取消

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

result := retry.Do(ctx, func() error {
	time.Sleep(2 * time.Second)
	return nil
}, retry.DefaultErrorHandlingOptions)
```

## 配置项

| 配置 | 说明 | 默认值 |
|------|------|--------|
| `MaxRetries` | 最大重试次数 | 3 |
| `RetryDelay` | 初始延迟 | 1 秒 |
| `MaxRetryDelay` | 最大延迟 | 30 秒 |
| `RetryStrategy` | 延迟策略 | 指数 |
| `BackoffMultiplier` | 指数退避乘数 | 2.0 |
| `JitterType` | 抖动类型 | 无 |
| `JitterFactor` | 抖动因子 | 0.0 |
| `Timeout` | 整体超时 | 0（不启用） |

更多用法见 `retry` 包测试（`retry_test.go`）。
