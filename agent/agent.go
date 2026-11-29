package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	agentcontext "github.com/sofiworker/keel/agent/context"
	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/model"
	"github.com/sofiworker/keel/agent/session"
	"github.com/sofiworker/keel/agent/tool"
)

const DefaultMaxModelCalls = 8

var (
	ErrConfig          = errors.New("invalid agent configuration")
	ErrInput           = errors.New("invalid agent input")
	ErrModelResponse   = errors.New("invalid model response")
	ErrModelIncomplete = errors.New("model generation did not complete")
	ErrModelCallLimit  = errors.New("model call limit reached before a final answer")
)

// Source reads the next user message or tool result. It returns io.EOF at the end of input.
type Source func(context.Context) (message.Message, error)

// Dispatch delivers an assistant reply or forwards its tool calls for execution.
// Tool results return through Source.
type Dispatch func(context.Context, message.Message) error

// Agent holds reusable configuration. Run keeps the session and pending calls local.
type Agent struct {
	generate model.GenerateFunc
	prompt   string
	tools    []tool.Definition
	allowed  map[string]struct{}
	prepare  agentcontext.PrepareFunc
}

type turn struct {
	pending    map[string]struct{}
	modelCalls int
}

// Option configures a new Agent.
type Option func(*Agent) error

// WithPrompt sets the instructions sent with each generation.
func WithPrompt(prompt string) Option {
	return func(a *Agent) error {
		a.prompt = prompt
		return nil
	}
}

// WithTools sets the tools available to the model and accepted for dispatch.
func WithTools(definitions ...tool.Definition) Option {
	definitions = slices.Clone(definitions)
	return func(a *Agent) error {
		allowed := make(map[string]struct{}, len(definitions))
		for _, definition := range definitions {
			if definition.Name == "" {
				return fmt.Errorf("%w: empty tool name", ErrConfig)
			}
			if _, exists := allowed[definition.Name]; exists {
				return fmt.Errorf("%w: duplicate tool name %q", ErrConfig, definition.Name)
			}
			allowed[definition.Name] = struct{}{}
		}
		a.tools, a.allowed = definitions, allowed
		return nil
	}
}

// WithContext sets the history preparation function used before each generation.
func WithContext(prepare agentcontext.PrepareFunc) Option {
	return func(a *Agent) error {
		a.prepare = prepare
		return nil
	}
}

// New builds an Agent around a single-generation function.
func New(generate model.GenerateFunc, options ...Option) (*Agent, error) {
	if generate == nil {
		return nil, fmt.Errorf("%w: model generator is required", ErrConfig)
	}
	a := &Agent{generate: generate}
	for _, option := range options {
		if option == nil {
			return nil, fmt.Errorf("%w: nil option", ErrConfig)
		}
		if err := option(a); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// Run drives one session until input closes or a stage fails. Each user message
// starts a turn, which can span several model calls and tool results. Run returns
// all accepted messages, including any calls still awaiting results on error.
func (a *Agent) Run(ctx context.Context, next Source, dispatch Dispatch) (session.Session, error) {
	var current session.Session
	if a.generate == nil || next == nil || dispatch == nil {
		return current, ErrConfig
	}
	seen := make(map[string]struct{})
	var active *turn

	for {
		if err := ctx.Err(); err != nil {
			return current, err
		}
		input, err := next(ctx)
		if err != nil {
			if active == nil {
				if errors.Is(err, io.EOF) {
					return current, nil
				}
				return current, fmt.Errorf("read input: %w", err)
			}
			return current, fmt.Errorf("read input with %d pending tool calls: %w", len(active.pending), err)
		}
		switch {
		case input.Role == message.User && input.ReplyTo == "" && len(input.Calls) == 0:
			if active != nil {
				return current, fmt.Errorf("%w: user input arrived before all tool results", ErrInput)
			}
			active = &turn{pending: make(map[string]struct{})}
		case active != nil && input.Role == message.Tool && len(input.Calls) == 0:
			if _, ok := active.pending[input.ReplyTo]; !ok {
				return current, fmt.Errorf("%w: no pending tool call %q", ErrInput, input.ReplyTo)
			}
			delete(active.pending, input.ReplyTo)
		default:
			return current, fmt.Errorf("%w: unexpected message for role %q", ErrInput, input.Role)
		}
		current.Append(input)
		if len(active.pending) != 0 {
			continue
		}

		request := model.Request{Prompt: a.prompt, Messages: current.History(), Tools: slices.Clone(a.tools)}
		if a.prepare != nil {
			preview := request
			preview.Tools = slices.Clone(request.Tools)
			request.Messages, err = a.prepare(ctx, preview)
			if err != nil {
				return current, fmt.Errorf("prepare model context: %w", err)
			}
		}
		if err := ctx.Err(); err != nil {
			return current, err
		}
		response, err := a.generate(ctx, request)
		if err != nil {
			return current, fmt.Errorf("generate response: %w", err)
		}
		active.modelCalls++
		if err := a.acceptResponse(response, active, seen); err != nil {
			return current, err
		}
		current.Append(response.Message)
		if err := ctx.Err(); err != nil {
			return current, err
		}
		if err := dispatch(ctx, response.Message); err != nil {
			return current, fmt.Errorf("dispatch response: %w", err)
		}
		if response.FinishReason == model.FinishStop {
			active = nil
		}
	}
}

func (a *Agent) acceptResponse(response model.Response, active *turn, seen map[string]struct{}) error {
	output := response.Message
	if output.Role != message.Assistant || output.ReplyTo != "" {
		return fmt.Errorf("%w: expected an assistant message", ErrModelResponse)
	}
	switch response.FinishReason {
	case model.FinishStop:
		if len(output.Calls) == 0 {
			return nil
		}
	case model.FinishTools:
		if len(output.Calls) != 0 {
			if active.modelCalls == DefaultMaxModelCalls {
				return ErrModelCallLimit
			}
			for _, call := range output.Calls {
				if _, ok := a.allowed[call.Name]; !ok {
					return fmt.Errorf("%w: undeclared tool %q", ErrModelResponse, call.Name)
				}
				if call.ID == "" {
					return fmt.Errorf("%w: tool call requires an ID", ErrModelResponse)
				}
				if _, ok := seen[call.ID]; ok {
					return fmt.Errorf("%w: duplicate tool call %q", ErrModelResponse, call.ID)
				}
				seen[call.ID] = struct{}{}
				active.pending[call.ID] = struct{}{}
			}
			return nil
		}
	case model.FinishLength, model.FinishFiltered:
		return fmt.Errorf("%w: %s", ErrModelIncomplete, response.FinishReason)
	}
	return fmt.Errorf("%w: finish reason %q with %d tool calls", ErrModelResponse, response.FinishReason, len(output.Calls))
}
