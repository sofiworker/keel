package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
)

type SessionID = string
type TurnID = string
type Revision = uint64
type EventSeq = uint64
type Checkpoint struct {
	ID                string
	Revision          uint64
	EventSeq          uint64
	ModelID           string
	ModelRevision     string
	Workspace         Workspace
	WorkspaceOverride bool
	WorkspaceBinding  WorkspaceBinding
	CompactionMode    CompactionMode
	ActiveTurnID      string
	Turns             []Turn
	Loaded            []ToolSelection
	CancelledInputs   []string
	Context           ContextState
	Compactions       []CompactionRecord
	Reports           []ToolReport
	ModelReports      []ModelReport
	Artifacts         []OffloadReference
}
type ModelReport struct {
	TurnID       string
	ModelCallID  string
	ActualModel  string
	Usage        *Usage
	FinishReason FinishReason
}
type SessionRecord = Checkpoint
type Commit struct {
	ExpectedRevision uint64
	OperationID      string
	Checkpoint       Checkpoint
	Events           []Event
}
type SessionReader interface {
	Load(context.Context, string) (Checkpoint, error)
}
type SessionWriter interface {
	Create(context.Context, SessionRecord) error
	Commit(context.Context, string, Commit) (uint64, error)
}
type EventReader interface {
	Events(context.Context, string, uint64, int) ([]Event, error)
}
type Store interface {
	SessionReader
	SessionWriter
	EventReader
}
type MemoryStore struct {
	mu         sync.Mutex
	sessions   map[string]Checkpoint
	events     map[string][]Event
	operations map[string]map[string]storedOperation
}
type storedOperation struct {
	digest   [32]byte
	revision uint64
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{sessions: make(map[string]Checkpoint), events: make(map[string][]Event), operations: make(map[string]map[string]storedOperation)}
}
func (s *MemoryStore) Create(ctx context.Context, checkpoint SessionRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if checkpoint.ID == "" || checkpoint.Revision != 0 {
		return ErrInput
	}
	if err := validateCommit(Checkpoint{}, checkpoint); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[checkpoint.ID]; ok {
		return ErrConflict
	}
	s.sessions[checkpoint.ID] = clone(checkpoint)
	s.operations[checkpoint.ID] = make(map[string]storedOperation)
	return nil
}
func (s *MemoryStore) Load(ctx context.Context, id string) (Checkpoint, error) {
	if err := ctx.Err(); err != nil {
		return Checkpoint{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	checkpoint, ok := s.sessions[id]
	if !ok {
		return Checkpoint{}, ErrNotFound
	}
	return clone(checkpoint), nil
}
func (s *MemoryStore) Commit(ctx context.Context, id string, commit Commit) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if commit.OperationID == "" || commit.Checkpoint.ID != id {
		return 0, ErrInput
	}
	data, err := json.Marshal(commit)
	if err != nil {
		return 0, err
	}
	digest := sha256.Sum256(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.sessions[id]
	if !ok {
		return 0, ErrNotFound
	}
	if operation, ok := s.operations[id][commit.OperationID]; ok {
		if operation.digest != digest {
			return 0, ErrConflict
		}
		return operation.revision, nil
	}
	if current.Revision != commit.ExpectedRevision {
		return 0, ErrConflict
	}
	if err := validateCommit(current, commit.Checkpoint); err != nil {
		return 0, err
	}
	next := clone(commit.Checkpoint)
	next.Revision = current.Revision + 1
	for _, event := range commit.Events {
		event.SessionID = id
		event.Seq = uint64(len(s.events[id]) + 1)
		s.events[id] = append(s.events[id], clone(event))
	}
	next.EventSeq = uint64(len(s.events[id]))
	s.sessions[id] = next
	s.operations[id][commit.OperationID] = storedOperation{digest: digest, revision: next.Revision}
	return next.Revision, nil
}
func validateCommit(previous, next Checkpoint) error {
	if len(next.Turns) < len(previous.Turns) {
		return ErrConflict
	}
	for i, old := range previous.Turns {
		updated := next.Turns[i]
		if old.ID != updated.ID || len(updated.Messages) < len(old.Messages) {
			return ErrConflict
		}
		if old.InputID != updated.InputID || old.InputDigest != updated.InputDigest || old.ModelID != updated.ModelID || old.ModelRevision != updated.ModelRevision || len(updated.Executions) < len(old.Executions) || len(updated.ModelCalls) < len(old.ModelCalls) {
			return ErrConflict
		}
		if old.Prompt != nil && !sameJSON(old.Prompt, updated.Prompt) {
			return ErrConflict
		}
		for j, execution := range old.Executions {
			changed := updated.Executions[j]
			if execution.ID != changed.ID || execution.ToolVersion != changed.ToolVersion || execution.ModelCallID != changed.ModelCallID || !sameJSON(execution.Call, changed.Call) {
				return ErrConflict
			}
			if execution.Output != nil && !sameJSON(execution, changed) {
				return ErrConflict
			}
			if execution.Approval != nil && execution.Approval.Decision != nil && !sameJSON(execution.Approval, changed.Approval) {
				return ErrConflict
			}
		}
		for j, call := range old.ModelCalls {
			changed := updated.ModelCalls[j]
			if call.ID != changed.ID || !sameJSON(call.Tools, changed.Tools) || !sameJSON(call.ToolVersions, changed.ToolVersions) {
				return ErrConflict
			}
			if call.Status != "running" && !sameJSON(call, changed) {
				return ErrConflict
			}
		}
		for j, message := range old.Messages {
			a, _ := json.Marshal(message)
			b, _ := json.Marshal(updated.Messages[j])
			if string(a) != string(b) {
				return ErrConflict
			}
		}
		if old.terminal() {
			a, _ := json.Marshal(old)
			b, _ := json.Marshal(updated)
			if string(a) != string(b) {
				return ErrConflict
			}
		}
	}
	active := 0
	seen := make(map[string]bool)
	for i, turn := range next.Turns {
		if turn.ID == "" || seen[turn.ID] {
			return ErrConflict
		}
		seen[turn.ID] = true
		if !turn.terminal() {
			active++
			if turn.ID != next.ActiveTurnID || i != len(next.Turns)-1 {
				return ErrConflict
			}
		}
	}
	if active > 1 || (active == 0 && next.ActiveTurnID != "") {
		return ErrConflict
	}
	return nil
}

func sameJSON(a, b any) bool {
	first, err := json.Marshal(a)
	if err != nil {
		return false
	}
	second, err := json.Marshal(b)
	return err == nil && string(first) == string(second)
}
func (s *MemoryStore) Events(ctx context.Context, id string, after uint64, limit int) ([]Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, ErrInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[id]; !ok {
		return nil, ErrNotFound
	}
	entries := s.events[id]
	if after >= uint64(len(entries)) {
		return nil, nil
	}
	end := min(uint64(len(entries)), after+uint64(limit))
	return clone(entries[after:end]), nil
}
