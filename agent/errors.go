package agent

import "errors"

var (
	ErrConfig                  = errors.New("invalid agent configuration")
	ErrInput                   = errors.New("invalid input")
	ErrClosed                  = errors.New("queue closed")
	ErrQueueFull               = errors.New("queue capacity exceeded")
	ErrMessageNotPending       = errors.New("message is not pending")
	ErrConflict                = errors.New("revision or operation conflict")
	ErrNotFound                = errors.New("record not found")
	ErrSessionBusy             = errors.New("session is already running")
	ErrSessionNotRunning       = errors.New("session is not running")
	ErrModelResponse           = errors.New("invalid model response")
	ErrModelBindingUnavailable = errors.New("model binding unavailable")
	ErrUnsupportedCapability   = errors.New("unsupported capability")
	ErrContextLimit            = errors.New("context input limit exceeded")
	ErrBudgetUnknown           = errors.New("context budget unknown")
	ErrCompactionStale         = errors.New("compaction sources changed")
	ErrCompactionInputLimit    = errors.New("compaction input limit exceeded")
	ErrToolUnavailable         = errors.New("tool unavailable")
	ErrToolDenied              = errors.New("tool denied")
	ErrExecutionUnknown        = errors.New("execution outcome unknown")
	ErrDispatchLagged          = errors.New("dispatch queue full")
	ErrCheckpoint              = errors.New("session checkpoint failed")
	ErrCallLimit               = errors.New("turn call limit reached")
	ErrApprovalStale           = errors.New("approval invalidated by tool policy change; request the operation again")
)
