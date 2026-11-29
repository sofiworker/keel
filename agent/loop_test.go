package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/sofiworker/keel/agent"
	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/model"
	"github.com/sofiworker/keel/agent/tool"
)

func ExampleAgent_Run() {
	queue := []message.Message{{Role: message.User, Text: "What is 19 + 23?"}}
	a, err := agent.New(func(_ context.Context, request model.Request) (model.Response, error) {
		last := request.Messages[len(request.Messages)-1]
		switch {
		case last.Role == message.Tool:
			return model.Response{
				Message:      message.Message{Role: message.Assistant, Text: "The sum is " + last.Text + "."},
				FinishReason: model.FinishStop,
			}, nil
		case len(request.Messages) == 1:
			return model.Response{
				Message: message.Message{Role: message.Assistant, Calls: []tool.Call{
					{ID: "add-1", Name: "add", Arguments: `{"left":19,"right":23}`},
				}},
				FinishReason: model.FinishTools,
			}, nil
		default:
			previous := request.Messages[len(request.Messages)-2]
			return model.Response{Message: previous, FinishReason: model.FinishStop}, nil
		}
	}, agent.WithTools(tool.Definition{
		Name:        "add",
		Description: "Adds two integers",
		InputSchema: `{"type":"object","properties":{"left":{"type":"integer"},"right":{"type":"integer"}},"required":["left","right"]}`,
	}))
	if err != nil {
		panic(err)
	}

	answers := 0
	history, err := a.Run(context.Background(), func(context.Context) (message.Message, error) {
		if len(queue) == 0 {
			return message.Message{}, io.EOF
		}
		input := queue[0]
		queue = queue[1:]
		return input, nil
	}, func(_ context.Context, output message.Message) error {
		if len(output.Calls) == 0 {
			fmt.Println(output.Text)
			answers++
			if answers == 1 {
				queue = append(queue, message.Message{Role: message.User, Text: "What was the sum again?"})
			}
			return nil
		}
		for _, call := range output.Calls {
			var args struct {
				Left  int `json:"left"`
				Right int `json:"right"`
			}
			if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
				return err
			}
			queue = append(queue, message.Message{
				Role: message.Tool, ReplyTo: call.ID, Text: fmt.Sprint(args.Left + args.Right),
			})
		}
		return nil
	})
	if err != nil {
		panic(err)
	}
	fmt.Println("Messages in session:", len(history.History()))

	// Output:
	// The sum is 42.
	// The sum is 42.
	// Messages in session: 6
}

func TestRun(t *testing.T) {
	question := message.Message{Role: message.User, Text: "What is the total?"}
	answer := message.Message{Role: message.Assistant, Text: "The total is 42."}
	price := message.Message{Role: message.Tool, ReplyTo: "price", Text: "40"}
	tax := message.Message{Role: message.Tool, ReplyTo: "tax", Text: "2"}
	calls := message.Message{Role: message.Assistant, Calls: []tool.Call{
		{ID: "price", Name: "lookup_price"}, {ID: "tax", Name: "lookup_tax"},
	}}
	final := model.Response{Message: answer, FinishReason: model.FinishStop}
	askTools := model.Response{Message: calls, FinishReason: model.FinishTools}
	definitions := []tool.Definition{{Name: "lookup_price"}, {Name: "lookup_tax"}}

	for _, tt := range []struct {
		name         string
		generations  []model.Response
		reports      []message.Message
		wantRequests [][]message.Message
		wantHistory  []message.Message
		wantSent     []message.Message
		wantErr      error
	}{
		{
			name: "direct answer", generations: []model.Response{final},
			wantRequests: [][]message.Message{{question}},
			wantHistory:  []message.Message{question, answer}, wantSent: []message.Message{answer},
		},
		{
			name: "both tool results before next generation", generations: []model.Response{askTools, final},
			reports:      []message.Message{tax, price},
			wantRequests: [][]message.Message{{question}, {question, calls, tax, price}},
			wantHistory:  []message.Message{question, calls, tax, price, answer},
			wantSent:     []message.Message{calls, answer},
		},
		{
			name: "input closes with pending tool calls", generations: []model.Response{askTools},
			reports:      []message.Message{price},
			wantRequests: [][]message.Message{{question}},
			wantHistory:  []message.Message{question, calls, price},
			wantSent:     []message.Message{calls}, wantErr: io.EOF,
		},
		{
			name: "new turn cannot start while waiting for a tool", generations: []model.Response{askTools},
			reports:      []message.Message{price, question},
			wantRequests: [][]message.Message{{question}},
			wantHistory:  []message.Message{question, calls, price},
			wantSent:     []message.Message{calls}, wantErr: agent.ErrInput,
		},
		{
			name: "duplicate call IDs block batch dispatch",
			generations: []model.Response{{
				Message:      message.Message{Role: message.Assistant, Calls: []tool.Call{calls.Calls[0], calls.Calls[0]}},
				FinishReason: model.FinishTools,
			}},
			wantRequests: [][]message.Message{{question}}, wantHistory: []message.Message{question},
			wantErr: agent.ErrModelResponse,
		},
		{
			name: "undeclared tool blocks batch dispatch",
			generations: []model.Response{{
				Message:      message.Message{Role: message.Assistant, Calls: []tool.Call{calls.Calls[0], {ID: "other", Name: "other"}}},
				FinishReason: model.FinishTools,
			}},
			wantRequests: [][]message.Message{{question}}, wantHistory: []message.Message{question},
			wantErr: agent.ErrModelResponse,
		},
		{
			name:         "truncated message is not dispatched as a reply",
			generations:  []model.Response{{Message: answer, FinishReason: model.FinishLength}},
			wantRequests: [][]message.Message{{question}}, wantHistory: []message.Message{question},
			wantErr: agent.ErrModelIncomplete,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			queue := []message.Message{question}
			var requests [][]message.Message
			var sent []message.Message
			a, err := agent.New(func(_ context.Context, request model.Request) (model.Response, error) {
				if request.Prompt != "Answer about the order." || !reflect.DeepEqual(request.Tools, definitions) {
					t.Fatalf("unexpected request configuration: %+v", request)
				}
				index := len(requests)
				requests = append(requests, request.Messages)
				if index >= len(tt.generations) {
					return model.Response{}, errors.New("unexpected model request")
				}
				return tt.generations[index], nil
			}, agent.WithPrompt("Answer about the order."), agent.WithTools(definitions...))
			if err != nil {
				t.Fatal(err)
			}
			result, err := a.Run(t.Context(), func(context.Context) (message.Message, error) {
				if len(queue) == 0 {
					return message.Message{}, io.EOF
				}
				input := queue[0]
				queue = queue[1:]
				return input, nil
			}, func(_ context.Context, output message.Message) error {
				sent = append(sent, output)
				if len(output.Calls) > 0 {
					queue = append(queue, tt.reports...)
				}
				return nil
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Run error = %v, want %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(requests, tt.wantRequests) {
				t.Fatalf("model histories = %+v, want %+v", requests, tt.wantRequests)
			}
			if !reflect.DeepEqual(sent, tt.wantSent) {
				t.Fatalf("dispatched = %+v, want %+v", sent, tt.wantSent)
			}
			if history := result.History(); !reflect.DeepEqual(history, tt.wantHistory) {
				t.Fatalf("session history = %+v, want %+v", history, tt.wantHistory)
			}
		})
	}
}

func TestRunPreparesRequestHistory(t *testing.T) {
	old := message.Message{Role: message.User, Text: "First question"}
	latest := message.Message{Role: message.User, Text: "Second question"}
	answer := message.Message{Role: message.Assistant, Text: "Answer"}
	count := 0
	a, err := agent.New(func(_ context.Context, request model.Request) (model.Response, error) {
		count++
		if len(request.Messages) != 1 || request.Tools[0].Name != "lookup" {
			t.Fatalf("unexpected prepared request: %+v", request)
		}
		return model.Response{Message: answer, FinishReason: model.FinishStop}, nil
	}, agent.WithTools(tool.Definition{Name: "lookup"}), agent.WithContext(
		func(_ context.Context, request model.Request) ([]message.Message, error) {
			if count == 1 && !reflect.DeepEqual(request.Messages, []message.Message{old, answer, latest}) {
				t.Fatalf("unexpected input to context preparation: %+v", request.Messages)
			}
			request.Tools[0].Name = "modified"
			return request.Messages[len(request.Messages)-1:], nil
		},
	))
	if err != nil {
		t.Fatal(err)
	}
	inputs := []message.Message{old, latest}
	result, err := a.Run(t.Context(), func(context.Context) (message.Message, error) {
		if count == len(inputs) {
			return message.Message{}, io.EOF
		}
		return inputs[count], nil
	}, func(context.Context, message.Message) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if history := result.History(); !reflect.DeepEqual(history, []message.Message{old, answer, latest, answer}) {
		t.Fatalf("session history = %+v", history)
	}
}

func TestRunModelCallLimitPerTurn(t *testing.T) {
	const turns = 2
	question := message.Message{Role: message.User, Text: "Look up the value"}
	queue := []message.Message{question}
	generations, replies, dispatchedCalls := 0, 0, 0
	a, err := agent.New(func(context.Context, model.Request) (model.Response, error) {
		generations++
		if generations == agent.DefaultMaxModelCalls {
			return model.Response{
				Message:      message.Message{Role: message.Assistant, Text: "First answer"},
				FinishReason: model.FinishStop,
			}, nil
		}
		return model.Response{
			Message: message.Message{Role: message.Assistant, Calls: []tool.Call{
				{ID: fmt.Sprint(generations), Name: "lookup"},
			}},
			FinishReason: model.FinishTools,
		}, nil
	}, agent.WithTools(tool.Definition{Name: "lookup"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Run(t.Context(), func(context.Context) (message.Message, error) {
		if len(queue) == 0 {
			return message.Message{}, io.EOF
		}
		input := queue[0]
		queue = queue[1:]
		return input, nil
	}, func(_ context.Context, output message.Message) error {
		if len(output.Calls) == 0 {
			replies++
			queue = append(queue, question)
			return nil
		}
		dispatchedCalls++
		queue = append(queue, message.Message{Role: message.Tool, ReplyTo: output.Calls[0].ID, Text: "42"})
		return nil
	})
	if !errors.Is(err, agent.ErrModelCallLimit) {
		t.Fatalf("Run error = %v, want model call limit error", err)
	}
	if generations != turns*agent.DefaultMaxModelCalls || replies != 1 || dispatchedCalls != generations-2 {
		t.Fatalf("generations = %d, replies = %d, dispatched calls = %d", generations, replies, dispatchedCalls)
	}
}

func TestNew(t *testing.T) {
	generate := func(context.Context, model.Request) (model.Response, error) {
		return model.Response{}, errors.New("unexpected call to model")
	}
	if _, err := agent.New(nil); !errors.Is(err, agent.ErrConfig) {
		t.Fatalf("nil generator error = %v", err)
	}
	for _, option := range []agent.Option{
		nil,
		agent.WithTools(tool.Definition{}),
		agent.WithTools(tool.Definition{Name: "lookup"}, tool.Definition{Name: "lookup"}),
	} {
		if _, err := agent.New(generate, option); !errors.Is(err, agent.ErrConfig) {
			t.Fatalf("invalid option error = %v", err)
		}
	}
}

func TestMyTest(t *testing.T) {
	ctx := t.Context()
	const maxMessages = 5
	const maxModelCalls = 2
	type turn struct {
		pending    map[string]struct{}
		modelCalls int
	}

	queue := []message.Message{
		{Role: message.User, Text: "Ready?"},
		{Role: message.User, Text: "Calculate the price and tax."},
	}
	var history []message.Message
	var turnEnds, callsPerTurn, requestSizes []int
	var answers []string
	seenCalls := make(map[string]struct{})
	var active *turn
	price := tool.Call{ID: "price", Name: "add", Arguments: `[19, 21]`}
	tax := tool.Call{ID: "tax", Name: "add", Arguments: `[1, 1]`}

	next := func() (message.Message, error) {
		if len(queue) == 0 {
			return message.Message{}, io.EOF
		}
		input := queue[0]
		queue = queue[1:]
		return input, nil
	}
	prepareContext := func() (model.Request, error) {
		start := 0
		// Drop whole completed turns until the active turn fits.
		for _, end := range turnEnds {
			if len(history)-start <= maxMessages {
				break
			}
			start = end
		}
		if len(history)-start > maxMessages {
			return model.Request{}, errors.New("active turn exceeds the context budget")
		}
		return model.Request{
			Prompt:   "Answer using the available tool results.",
			Messages: history[start:],
			Tools:    []tool.Definition{{Name: "add", Description: "Add two integers"}},
		}, nil
	}
	generate := func(request model.Request) (model.Response, error) {
		requestSizes = append(requestSizes, len(request.Messages))
		last := request.Messages[len(request.Messages)-1]
		switch {
		case last.Role == message.User && last.Text == "Ready?":
			return model.Response{
				Message:      message.Message{Role: message.Assistant, Text: "Ready."},
				FinishReason: model.FinishStop,
			}, nil
		case last.Role == message.User:
			return model.Response{
				Message:      message.Message{Role: message.Assistant, Calls: []tool.Call{price, tax}},
				FinishReason: model.FinishTools,
			}, nil
		case last.Role == message.Tool:
			messages := request.Messages
			if len(messages) != 4 || messages[0].Text != "Calculate the price and tax." ||
				!reflect.DeepEqual(messages[1].Calls, []tool.Call{price, tax}) ||
				messages[2].ReplyTo != tax.ID || messages[3].ReplyTo != price.ID {
				return model.Response{}, fmt.Errorf("expected current user input and a complete tool exchange, got %+v", messages)
			}
			return model.Response{
				Message: message.Message{
					Role: message.Assistant,
					Text: fmt.Sprintf("Price %s, tax %s.", messages[3].Text, messages[2].Text),
				},
				FinishReason: model.FinishStop,
			}, nil
		default:
			return model.Response{}, fmt.Errorf("unexpected model input role %q", last.Role)
		}
	}
	dispatch := func(output message.Message) error {
		if len(output.Calls) == 0 {
			answers = append(answers, output.Text)
			return nil
		}
		// Report the second call first to exercise pairing by call ID.
		for index := len(output.Calls) - 1; index >= 0; index-- {
			call := output.Calls[index]
			var args []int
			if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
				return fmt.Errorf("decode arguments for %s: %w", call.ID, err)
			}
			if len(args) != 2 {
				return fmt.Errorf("tool call %s requires two integers", call.ID)
			}
			queue = append(queue, message.Message{
				Role: message.Tool, ReplyTo: call.ID, Text: fmt.Sprint(args[0] + args[1]),
			})
		}
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			t.Fatal(err)
		}
		input, err := next()
		if errors.Is(err, io.EOF) {
			if active != nil {
				t.Fatalf("input ended with %d pending tool calls", len(active.pending))
			}
			break
		}
		if err != nil {
			t.Fatalf("read input: %v", err)
		}
		switch input.Role {
		case message.User:
			if active != nil {
				t.Fatal("received a user message before the previous turn ended")
			}
			active = &turn{pending: make(map[string]struct{})}
		case message.Tool:
			if active == nil {
				t.Fatal("received a tool result with no active turn")
			}
			if _, ok := active.pending[input.ReplyTo]; !ok {
				t.Fatalf("no pending tool call %q", input.ReplyTo)
			}
			delete(active.pending, input.ReplyTo)
		default:
			t.Fatalf("unexpected input role %q", input.Role)
		}
		history = append(history, input)
		if len(active.pending) != 0 {
			continue
		}

		request, err := prepareContext()
		if err != nil {
			t.Fatalf("prepare context: %v", err)
		}
		response, err := generate(request)
		if err != nil {
			t.Fatalf("generate response: %v", err)
		}
		active.modelCalls++
		output := response.Message
		if output.Role != message.Assistant {
			t.Fatalf("unexpected model output role %q", output.Role)
		}
		switch response.FinishReason {
		case model.FinishTools:
			if active.modelCalls >= maxModelCalls || len(output.Calls) == 0 {
				t.Fatalf("cannot dispatch %d tool calls after %d model calls", len(output.Calls), active.modelCalls)
			}
			for _, call := range output.Calls {
				if call.ID == "" || call.Name != "add" {
					t.Fatalf("invalid tool call %+v", call)
				}
				if _, ok := seenCalls[call.ID]; ok {
					t.Fatalf("duplicate tool call %q", call.ID)
				}
				seenCalls[call.ID] = struct{}{}
				active.pending[call.ID] = struct{}{}
			}
		case model.FinishStop:
			if len(output.Calls) != 0 {
				t.Fatal("received tool calls in a final answer")
			}
		default:
			t.Fatalf("model did not complete: %q", response.FinishReason)
		}
		history = append(history, output)
		if err := dispatch(output); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		if response.FinishReason == model.FinishStop {
			turnEnds = append(turnEnds, len(history))
			callsPerTurn = append(callsPerTurn, active.modelCalls)
			active = nil
		}
	}

	if want := []string{"Ready.", "Price 40, tax 2."}; !reflect.DeepEqual(answers, want) {
		t.Fatalf("answers = %q, want %q", answers, want)
	}
	if want := []int{1, 2}; !reflect.DeepEqual(callsPerTurn, want) {
		t.Fatalf("model calls per turn = %v, want %v", callsPerTurn, want)
	}
	if want := []int{1, 3, 4}; !reflect.DeepEqual(requestSizes, want) {
		t.Fatalf("model request sizes = %v, want %v", requestSizes, want)
	}
	if len(history) != 7 || history[0].Text != "Ready?" {
		t.Fatalf("context trimming changed session history: %+v", history)
	}
}
