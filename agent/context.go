package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
)

type ContextEntry struct {
	ID         string
	TurnID     string
	Messages   []Message
	Summary    string
	References []OffloadReference
	Labels     []Label
}
type ContextState struct {
	Version       uint64
	Generation    uint64
	ModelID       string
	ModelRevision string
	Prompt        SystemPrompt
	Entries       []ContextEntry
	Continuation  *ContinuationState
}

func restoredEntries(checkpoint Checkpoint) []ContextEntry {
	var entries []ContextEntry
	for _, turn := range checkpoint.Turns {
		for _, message := range turn.Messages {
			if message.Role == User || (message.Role == Assistant && len(message.Calls) == 0) {
				entries = append(entries, ContextEntry{ID: message.ID, TurnID: turn.ID, Messages: []Message{clone(message)}})
				continue
			}
			if len(message.Calls) == 0 {
				continue
			}
			batch := []Message{clone(message)}
			for _, call := range message.Calls {
				for _, result := range turn.Messages {
					if result.Role == Tools && result.ReplyTo == call.ID {
						batch = append(batch, clone(result))
						break
					}
				}
			}
			if len(batch) == len(message.Calls)+1 {
				entries = append(entries, ContextEntry{ID: message.ID, TurnID: turn.ID, Messages: batch})
			}
		}
	}
	return entries
}

type Context struct {
	state     ContextState
	compactor Compactor
	labels    labels
}
type PreparedRequest struct {
	Request   Request
	Input     Measurement
	HardInput int64
	Version   uint64
	Digest    string
}
type ContextUpdate struct {
	ExpectedVersion uint64
	Next            ContextState
	Prepared        PreparedRequest
	Record          CompactionRecord
}

func NewContext(compactor Compactor) *Context {
	return &Context{compactor: compactor, labels: make(labels)}
}
func (c *Context) Snapshot() ContextState { return clone(c.state) }
func (c *Context) Apply(update ContextUpdate) error {
	if c.state.Version != update.ExpectedVersion {
		return ErrCompactionStale
	}
	c.state = clone(update.Next)
	return nil
}
func (c *Context) BuildRequest(ctx context.Context, binding Binding, tools []ToolDefinition, mode CompactionMode) (PreparedRequest, error) {
	return c.prepare(ctx, c.Snapshot(), binding, tools, mode)
}
func (c *Context) prepare(ctx context.Context, state ContextState, binding Binding, tools []ToolDefinition, mode CompactionMode) (PreparedRequest, error) {
	request := Request{ModelID: binding.Model.ID, Prompt: state.Prompt.Content, Tools: append([]ToolDefinition(nil), tools...), MaxOutputTokens: binding.Model.MaxOutputTokens, NativeCompaction: mode == CompactionProvider, Continuation: clone(state.Continuation)}
	for _, entry := range state.Entries {
		if request.Continuation != nil && slices.Contains(request.Continuation.ConsumedGroups, entry.ID) {
			continue
		}
		messages := clone(entry.Messages)
		if entry.Summary != "" {
			text, err := c.labels.Render(Label{Name: ContextSummary, Data: ContextSummaryData{Content: entry.Summary, References: entry.References}})
			if err != nil {
				return PreparedRequest{}, err
			}
			messages = []Message{{ID: entry.ID, Role: User, Content: text, References: clone(entry.References)}}
		}
		for i := range messages {
			if request.Continuation != nil && slices.Contains(request.Continuation.ConsumedMessages, messages[i].ID) {
				continue
			}
			for _, reference := range messages[i].References {
				text, err := c.labels.Render(Label{Name: reference.Kind, Data: OffloadedData{ReferenceID: reference.ID, Preview: reference.Preview, Size: reference.Size, MediaType: reference.MediaType, ReadTool: ReadArtifact}})
				if err != nil {
					return PreparedRequest{}, err
				}
				messages[i].Content += "\n" + text
			}
			for _, label := range messages[i].Labels {
				text, err := c.labels.Render(label)
				if err != nil {
					return PreparedRequest{}, err
				}
				messages[i].Content += "\n" + text
			}
			request.GroupIDs = append(request.GroupIDs, entry.ID)
			request.Messages = append(request.Messages, messages[i])
		}
		if len(entry.Labels) > 0 && len(request.Messages) > 0 {
			last := &request.Messages[len(request.Messages)-1]
			for _, label := range entry.Labels {
				text, err := c.labels.Render(label)
				if err != nil {
					return PreparedRequest{}, err
				}
				last.Content += "\n" + text
			}
		}
	}
	counter := binding.Counter
	if counter == nil {
		counter = Token{}
	}
	measurement, err := counter.Count(ctx, clone(request))
	if err != nil {
		return PreparedRequest{}, fmt.Errorf("count request: %w", err)
	}
	if measurement.InputTokens < 0 {
		return PreparedRequest{}, ErrInput
	}
	hard := binding.Model.MaxInputTokens
	if binding.Model.Context > 0 {
		shared := binding.Model.Context - request.MaxOutputTokens
		if hard == 0 || shared < hard {
			hard = shared
		}
	}
	data, err := json.Marshal(request)
	if err != nil {
		return PreparedRequest{}, err
	}
	digest := sha256.Sum256(data)
	result := PreparedRequest{Request: request, Input: measurement, HardInput: hard, Version: state.Version, Digest: hex.EncodeToString(digest[:])}
	if mode != CompactionProvider && hard > 0 && !measurement.Known {
		return result, ErrBudgetUnknown
	}
	if measurement.Known && hard > 0 && measurement.InputTokens > hard {
		return result, ErrContextLimit
	}
	return result, nil
}

func (c *Context) PrepareUpdate(ctx context.Context, view ContextState, candidate CompactionCandidate, binding Binding, tools []ToolDefinition) (ContextUpdate, error) {
	plan := candidate.Plan
	if view.Generation != plan.Generation || candidate.Result.Summary == "" {
		return ContextUpdate{}, ErrCompactionStale
	}
	if len(plan.Covered) == 0 || len(view.Entries) < len(plan.Covered) {
		return ContextUpdate{}, ErrCompactionStale
	}
	start := slices.IndexFunc(view.Entries, func(entry ContextEntry) bool { return entry.ID == plan.Covered[0].ID })
	if start < 0 || start+len(plan.Covered) > len(view.Entries) {
		return ContextUpdate{}, ErrCompactionStale
	}
	for i, entry := range plan.Covered {
		if entryDigest(view.Entries[start+i]) != entryDigest(entry) {
			return ContextUpdate{}, ErrCompactionStale
		}
	}
	next := clone(view)
	var references []OffloadReference
	for _, entry := range plan.Covered {
		references = append(references, entry.References...)
		for _, message := range entry.Messages {
			references = append(references, message.References...)
		}
	}
	entry := ContextEntry{ID: plan.ID, Summary: candidate.Result.Summary, References: references}
	entries := append([]ContextEntry(nil), next.Entries[:start]...)
	entries = append(entries, entry)
	next.Entries = append(entries, next.Entries[start+len(plan.Covered):]...)
	next.Continuation = nil
	next.Version++
	before, err := c.prepare(ctx, view, binding, tools, CompactionDisabled)
	if err != nil && err != ErrContextLimit {
		return ContextUpdate{}, err
	}
	after, err := c.prepare(ctx, next, binding, tools, CompactionDisabled)
	if err != nil {
		return ContextUpdate{}, err
	}
	if !after.Input.Known || !before.Input.Known {
		return ContextUpdate{}, ErrBudgetUnknown
	}
	if after.Input.InputTokens >= before.Input.InputTokens {
		return ContextUpdate{}, ErrContextLimit
	}
	record := CompactionRecord{ID: plan.ID, Status: "applied", Covered: groupReferences(plan.Covered), Result: candidate.Result, Before: before.Input, After: after.Input}
	return ContextUpdate{ExpectedVersion: view.Version, Next: next, Prepared: after, Record: record}, nil
}
func (c *Context) PrepareNativeUpdate(ctx context.Context, view ContextState, request Request, native NativeCompaction, binding Binding, tools []ToolDefinition) (ContextUpdate, error) {
	if native.State.Adapter == "" || len(native.State.Payload) == 0 || !json.Valid(native.State.Payload) {
		return ContextUpdate{}, ErrModelResponse
	}
	allowed := make(map[string]bool)
	for _, group := range request.GroupIDs {
		allowed[group] = true
	}
	if request.Continuation != nil {
		for _, group := range request.Continuation.ConsumedGroups {
			allowed[group] = true
		}
	}
	for _, id := range append(append([]string(nil), native.CoveredGroups...), native.State.ConsumedGroups...) {
		if !allowed[id] {
			return ContextUpdate{}, ErrModelResponse
		}
	}
	messageIDs := make(map[string]bool)
	for _, message := range request.Messages {
		messageIDs[message.ID] = true
	}
	if request.Continuation != nil {
		for _, key := range request.Continuation.ConsumedMessages {
			messageIDs[key] = true
		}
		for _, group := range request.Continuation.ConsumedGroups {
			allowed[group] = true
		}
	}
	for _, key := range native.State.ConsumedMessages {
		if key == "" || !messageIDs[key] {
			return ContextUpdate{}, ErrModelResponse
		}
	}
	next := clone(view)
	next.Version++
	next.Continuation = clone(&native.State)
	next.Entries = slices.DeleteFunc(next.Entries, func(entry ContextEntry) bool { return slices.Contains(native.CoveredGroups, entry.ID) })
	prepared, err := c.prepare(ctx, next, binding, tools, CompactionProvider)
	if err != nil {
		return ContextUpdate{}, err
	}
	return ContextUpdate{ExpectedVersion: view.Version, Next: next, Prepared: prepared, Record: CompactionRecord{Status: "applied", Native: clone(&native), After: prepared.Input}}, nil
}
func entryDigest(entry ContextEntry) string {
	data, _ := json.Marshal(entry)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
