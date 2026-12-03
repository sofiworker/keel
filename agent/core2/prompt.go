package core2

import "context"

type Prompt interface {
	Build(context.Context, PromptContext) (SystemPrompt, error)
}
type PromptContext struct {
	SessionID string
	TurnID    string
	Model     Model
	Workspace WorkspaceSnapshot
}
type SystemPrompt struct {
	Content string
	Version string
}
type PromptFunc func(context.Context, PromptContext) (SystemPrompt, error)

func (f PromptFunc) Build(ctx context.Context, input PromptContext) (SystemPrompt, error) {
	return f(ctx, input)
}

type StaticPrompt string

func (p StaticPrompt) Build(ctx context.Context, _ PromptContext) (SystemPrompt, error) {
	if err := ctx.Err(); err != nil {
		return SystemPrompt{}, err
	}
	return SystemPrompt{Content: string(p)}, nil
}
