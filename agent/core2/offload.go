package core2

import (
	"context"
	"fmt"
	"sync"

	"github.com/sofiworker/keel/agent/id"
)

const ReadArtifact = "read_artifact"

func needsArtifacts(state ContextState, threshold int) bool {
	for _, entry := range state.Entries {
		if len(entry.References) > 0 {
			return true
		}
		for _, message := range entry.Messages {
			if len(message.References) > 0 || len(message.Content) > threshold {
				return true
			}
		}
	}
	return false
}

type OffloadReference struct {
	ID        string
	Kind      string
	MediaType string
	Size      int64
	Preview   string
}
type ArtifactStore interface {
	Put(context.Context, []byte) (string, error)
	Read(context.Context, string, int64, int64) ([]byte, error)
}
type MemoryArtifactStore struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func NewMemoryArtifactStore() *MemoryArtifactStore {
	return &MemoryArtifactStore{data: make(map[string][]byte)}
}
func (s *MemoryArtifactStore) Put(ctx context.Context, data []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	key := id.NewV7()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = append([]byte(nil), data...)
	return key, nil
}
func (s *MemoryArtifactStore) Read(ctx context.Context, key string, offset, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if offset < 0 || limit < 1 || limit > 1<<20 {
		return nil, ErrInput
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.data[key]
	if !ok {
		return nil, ErrNotFound
	}
	if offset >= int64(len(data)) {
		return []byte{}, nil
	}
	end := min(offset+limit, int64(len(data)))
	return append([]byte(nil), data[offset:end]...), nil
}
func offload(ctx context.Context, message Message, store ArtifactStore, threshold int) (Message, error) {
	message = clone(message)
	if store == nil || len(message.Content) <= threshold {
		return message, nil
	}
	key, err := store.Put(ctx, []byte(message.Content))
	if err != nil {
		return Message{}, fmt.Errorf("offload: %w", err)
	}
	kind := InputOffloaded
	if message.Role == Tools || message.Role == Assistant {
		kind = ToolOutputOffloaded
	}
	preview := []rune(message.Content)
	if len(preview) > 128 {
		preview = preview[:128]
	}
	message.References = append(message.References, OffloadReference{ID: key, Kind: kind, MediaType: "text/plain", Size: int64(len(message.Content)), Preview: string(preview)})
	message.Content = ""
	return message, nil
}
