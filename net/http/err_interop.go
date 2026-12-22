package http

import (
	"errors"
	stdhttp "net/http"
	"strconv"

	keelerr "github.com/sofiworker/keel/err"
)

// GerrStatus 返回 err.Kind 对应的 HTTP 状态码；KindUnknown 与未知 Kind 返回 500。
// GerrStatus returns the HTTP status for a err.Kind; KindUnknown and unknown kinds yield 500.
func GerrStatus(k keelerr.Kind) int {
	return statusFromKind(k)
}

// KindFromStatus 返回 HTTP 状态码对应的 err.Kind，是 GerrStatus 的近似逆映射：
// 4xx 中未单独映射的归为 KindInvalid，5xx 中未单独映射的归为 KindInternal，其余为 KindUnknown。
// KindFromStatus returns the err.Kind for an HTTP status, approximately inverting
// GerrStatus: unmapped 4xx become KindInvalid, unmapped 5xx KindInternal, others KindUnknown.
func KindFromStatus(status int) keelerr.Kind {
	switch status {
	case stdhttp.StatusNotFound, stdhttp.StatusGone:
		return keelerr.KindNotFound
	case stdhttp.StatusConflict, stdhttp.StatusPreconditionFailed:
		return keelerr.KindConflict
	case stdhttp.StatusUnauthorized, stdhttp.StatusForbidden:
		return keelerr.KindPermission
	case stdhttp.StatusServiceUnavailable, stdhttp.StatusTooManyRequests, stdhttp.StatusBadGateway:
		return keelerr.KindUnavailable
	case stdhttp.StatusGatewayTimeout, stdhttp.StatusRequestTimeout:
		return keelerr.KindTimeout
	case StatusClientClosedRequest:
		return keelerr.KindCanceled
	}
	switch {
	case status >= 400 && status < 500:
		return keelerr.KindInvalid
	case status >= 500:
		return keelerr.KindInternal
	}
	return keelerr.KindUnknown
}

// FromGerr 把错误链中的 *err.Error 转换为 HTTPError：状态码按 Kind 映射，Message 取 err 的
// Message（会返回给客户端，业务应只在其中放可公开的文本），Cause 保留原错误。
// 链中已有 HTTPError 时原样返回它；没有 *err.Error 时返回 (HTTPError{}, false)。
// FromGerr converts the *err.Error in err's chain into an HTTPError: the status follows
// the Kind, Message is the err Message (sent to clients, so keep it publishable) and
// Cause keeps the original error. An HTTPError already in the chain is returned as-is;
// without a *err.Error it returns (HTTPError{}, false).
func FromGerr(err error) (HTTPError, bool) {
	var he HTTPError
	if errors.As(err, &he) {
		return he, true
	}
	ge, ok := keelerr.ErrorOf(err)
	if !ok {
		return HTTPError{}, false
	}
	return HTTPError{Status: statusFromKind(ge.Kind), Message: ge.Message, Cause: err}, true
}

// ToGerr 把 HTTPError 转换为 *err.Error：Kind 由状态码推导，Code 为 "http_<status>"，
// Meta 记录 "http_status"，Cause 链保持不变。err 为 nil 时返回 nil；不含 HTTPError 时按
// StatusFromError 推导状态码。
// ToGerr converts an HTTPError into a *err.Error: the Kind derives from the status, Code
// is "http_<status>", Meta records "http_status" and the cause chain is kept. A nil err
// yields nil; without an HTTPError the status comes from StatusFromError.
func ToGerr(err error) *keelerr.Error {
	if err == nil {
		return nil
	}
	if ge, ok := keelerr.ErrorOf(err); ok {
		return ge
	}
	status, he := classifyError(err)
	msg := statusText(status)
	if he != nil && he.Message != "" {
		msg = he.Message
	}
	return keelerr.New(msg,
		keelerr.WithKind(KindFromStatus(status)),
		keelerr.WithCode("http_"+strconv.Itoa(status)),
		keelerr.WithMeta("http_status", status),
		keelerr.WithCause(err),
	)
}
