package context

import (
	"context"

	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/model"
)

// PrepareFunc inspects the full request and returns the history to send to the
// model. The history must preserve the current input and complete tool exchanges.
type PrepareFunc func(context.Context, model.Request) ([]message.Message, error)
