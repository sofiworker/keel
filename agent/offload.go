package agent

import (
	"context"
	"fmt"
	"sync"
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
			for _, part := range message.Parts {
				if part.Ref != nil || len(part.Text) > threshold || len(part.Data) > threshold {
					return true
				}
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
	key := newID()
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
	if store == nil {
		return message, nil
	}
	kind := InputOffloaded
	if message.Role == Tools || message.Role == Assistant {
		kind = ToolOutputOffloaded
	}
	if len(message.Content) > threshold {
		key, err := store.Put(ctx, []byte(message.Content))
		if err != nil {
			return Message{}, fmt.Errorf("offload: %w", err)
		}
		preview := []rune(message.Content)
		if len(preview) > 128 {
			preview = preview[:128]
		}
		message.References = append(message.References, OffloadReference{ID: key, Kind: kind, MediaType: "text/plain", Size: int64(len(message.Content)), Preview: string(preview)})
		message.Content = ""
	}
	for i := range message.Parts {
		part := &message.Parts[i]
		var raw []byte
		mediaType := part.MediaType
		previewText := ""
		switch {
		case len(part.Data) > threshold:
			raw = part.Data
			if mediaType == "" {
				mediaType = "application/octet-stream"
			}
		case (part.Kind == PartText || part.Kind == PartThinking) && len(part.Text) > threshold:
			raw = []byte(part.Text)
			if mediaType == "" {
				mediaType = "text/plain"
			}
			runes := []rune(part.Text)
			if len(runes) > 128 {
				runes = runes[:128]
			}
			previewText = string(runes)
		default:
			continue
		}
		key, err := store.Put(ctx, raw)
		if err != nil {
			return Message{}, fmt.Errorf("offload: %w", err)
		}
		ref := OffloadReference{ID: key, Kind: kind, MediaType: mediaType, Size: int64(len(raw)), Preview: previewText}
		part.Ref = &ref
		part.Data = nil
		part.Text = ""
		message.References = append(message.References, ref)
	}
	return message, nil
}

// ResolvePart restores an offloaded Part's Text or Data from store when Part.Ref is set.
func ResolvePart(ctx context.Context, part Part, store ArtifactStore) (Part, error) {
	part = clone(part)
	if part.Ref == nil || len(part.Data) > 0 || part.Text != "" {
		return part, nil
	}
	if store == nil {
		return Part{}, ErrConfig
	}
	const chunkSize int64 = 1 << 20
	var out []byte
	var offset int64
	for {
		chunk, err := store.Read(ctx, part.Ref.ID, offset, chunkSize)
		if err != nil {
			return Part{}, fmt.Errorf("resolve part %s: %w", part.Ref.ID, err)
		}
		if len(chunk) == 0 {
			break
		}
		out = append(out, chunk...)
		offset += int64(len(chunk))
		if part.Ref.Size > 0 && offset >= part.Ref.Size {
			break
		}
		if int64(len(chunk)) < chunkSize {
			break
		}
	}
	if part.MediaType == "" {
		part.MediaType = part.Ref.MediaType
	}
	if part.Kind == PartText || part.Kind == PartThinking {
		part.Text = string(out)
	} else {
		part.Data = out
	}
	return part, nil
}
