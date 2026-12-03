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
	if renderer := l[label.Name]; renderer != nil {
		return renderer.Render(label)
	}
	data, err := json.Marshal(label.Data)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("<%s>%s</%s>", label.Name, html.EscapeString(string(data)), label.Name), nil
}
