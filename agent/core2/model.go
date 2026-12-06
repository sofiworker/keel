package core2

import (
	"context"
	"encoding/json"
)

type Model struct {
	ID                 string
	Revision           string
	Context            int64
	MaxInputTokens     int64
	MaxOutputTokens    int64
	Stream             bool
	SupportsTools      bool
	SupportsCompaction bool
	SupportsMedia      bool
}

type Binding struct {
	Model   Model
	Client  Client
	Counter Counter
}

type Request struct {
	ModelID          string
	Prompt           string
	Messages         []Message
	GroupIDs         []string
	Tools            []ToolDefinition
	MaxOutputTokens  int64
	Continuation     *ContinuationState
	NativeCompaction bool
}

type FinishReason string

const (
	FinishStop       FinishReason = "stop"
	FinishTools      FinishReason = "tool_calls"
	FinishLength     FinishReason = "length"
	FinishFiltered   FinishReason = "filtered"
	FinishCompaction FinishReason = "compaction"
)

type Usage struct {
	Input       int64
	Output      int64
	Cache       int64
	CacheCreate int64
}

type Response struct {
	Message      Message
	FinishReason FinishReason
	ActualModel  string
	Usage        *Usage
	Compaction   *NativeCompaction
}

// ContinuationState is owned by the model adapter. Payload is persisted verbatim.
type ContinuationState struct {
	Adapter          string
	Version          string
	Payload          json.RawMessage
	ConsumedGroups   []string
	ConsumedMessages []string
	InputTokens      *int64
}

type NativeCompaction struct {
	State         ContinuationState
	CoveredGroups []string
	Usage         *Usage
	Pause         bool
}

type ContextCompactingClient interface {
	CompactContext(context.Context, Request) (NativeCompaction, error)
}
