package core2

import (
	"encoding/json"
	"fmt"
	"html"
)

const (
	ToolOutputOffloaded = "tool_output_offloaded"
	InputOffloaded      = "input_offloaded"
	ContextSummary      = "context_summary"
	TurnInterrupted     = "turn_interrupted"
)

type Label struct {
	Name string
	Data any
}
type LabelRenderer interface{ Render(Label) (string, error) }
type LabelRendererFunc func(Label) (string, error)

func (f LabelRendererFunc) Render(label Label) (string, error) { return f(label) }

// TypedLabelRenderer adapts a typed callback to LabelRenderer without manual type assertions.
func TypedLabelRenderer[T any](fn func(T) (string, error)) LabelRenderer {
	return LabelRendererFunc(func(label Label) (string, error) {
		if fn == nil {
			return "", ErrConfig
		}
		data, ok := label.Data.(T)
		if !ok {
			return "", ErrInput
		}
		return fn(data)
	})
}

// DefaultLabelRenderer renders a Label as an escaped XML-like tag.
func DefaultLabelRenderer(label Label) (string, error) {
	data, err := json.Marshal(label.Data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("<%s>%s</%s>", label.Name, html.EscapeString(string(data)), label.Name), nil
}

type OffloadedData struct {
	ReferenceID string
	Preview     string
	Size        int64
	MediaType   string
	ReadTool    string
}
type ToolOutputOffloadedData = OffloadedData
type InputOffloadedData = OffloadedData
type ContextSummaryData struct {
	Content    string
	References []OffloadReference
}
type TurnInterruptedData struct {
	TurnID string
	Reason string
}
type labels map[string]LabelRenderer

func (l labels) Render(label Label) (string, error) {
	if label.Name == "" {
		return "", ErrInput
	}
	if renderer := l[label.Name]; renderer != nil {
		return renderer.Render(label)
	}
	if self, ok := label.Data.(LabelRenderer); ok {
		return self.Render(label)
	}
	if fallback := l[""]; fallback != nil {
		return fallback.Render(label)
	}
	return DefaultLabelRenderer(label)
}
