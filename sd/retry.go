package sd

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/sofiworker/keel/retry"
)

// RetryStrategy 重试策略，定义收敛到 retry。
type RetryStrategy = retry.RetryStrategy

const (
	RetryStrategyExponential RetryStrategy = retry.RetryStrategyExponential
	RetryStrategyLinear      RetryStrategy = retry.RetryStrategyLinear
	RetryStrategyFixed       RetryStrategy = retry.RetryStrategyFixed
	RetryStrategyRandom      RetryStrategy = retry.RetryStrategyRandom
)

// retryWithBackoff 复用 retry 的退避/抖动/回调实现，sd 只保留自己的
// 选项结构与默认行为。
func retryWithBackoff(fn func() error, options ErrorHandlingOptions) error {
	shouldRetry := options.ShouldRetry
	if shouldRetry == nil {
		shouldRetry = func(error) bool { return false }
	}

	result := retry.Do(context.Background(), fn, retry.ErrorHandlingOptions{
		MaxRetries:        options.MaxRetries,
		RetryDelay:        options.RetryDelay,
		MaxRetryDelay:     options.MaxRetryDelay,
		RetryStrategy:     options.RetryStrategy,
		BackoffMultiplier: options.BackoffMultiplier,
		TransientErrors:   options.TransientErrors,
		ShouldRetry:       shouldRetry,
		Timeout:           options.Timeout,
		OnRetry: func(attempt int, delay time.Duration, err error) {
			log.Printf("Attempt %d failed: %v, retrying in %v", attempt, err, delay)
		},
	})
	if result.Success {
		return nil
	}
	if result.Error == nil {
		result.Error = fmt.Errorf("operation failed after %d attempts", result.Attempts)
	}
	return fmt.Errorf("operation failed after %d attempts: %w", result.Attempts, result.Error)
}
