package model

import (
	"context"

	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/tool"
)

// Request contains the inputs for one model generation.
type Request struct {
	Prompt   string
	Messages []message.Message
	Tools    []tool.Definition
}

// FinishReason tells the agent how generation ended.
type FinishReason string

const (
	FinishStop     FinishReason = "stop"
	FinishTools    FinishReason = "tool_calls"
	FinishLength   FinishReason = "length"
	FinishFiltered FinishReason = "filtered"
)

// Response contains the assistant message and the reason generation ended.
type Response struct {
	Message      message.Message
	FinishReason FinishReason
}

// GenerateFunc requests a single generation from a model or gateway.
type GenerateFunc func(context.Context, Request) (Response, error)
