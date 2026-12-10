package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
)

// agentInput copies producer-owned messages before handing them to the queue.
type agentInput struct{ agent *Agent }

func (w agentInput) Enqueue(ctx context.Context, item QueuedMessage) (string, error) {
	ids, err := w.EnqueueBatch(ctx, []QueuedMessage{item})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}
func (w agentInput) EnqueueBatch(ctx context.Context, items []QueuedMessage) ([]string, error) {
	w.agent.inputMu.Lock()
	defer w.agent.inputMu.Unlock()
	items = append([]QueuedMessage(nil), items...)
	for i := range items {
		if items[i].Value.Message.Role != User || len(items[i].Value.Message.Calls) != 0 || items[i].Value.Message.ReplyTo != "" {
			return nil, ErrInput
		}
		if items[i].Value.ModelID != "" {
			if _, err := w.agent.model(items[i].Value.ModelID, ""); err != nil {
				return nil, err
			}
		}
		for j, part := range items[i].Value.Message.Parts {
			normalized, err := normalizePart(part)
			if err != nil {
				return nil, err
			}
			items[i].Value.Message.Parts[j] = normalized
		}
		items[i].Value.Message = clone(items[i].Value.Message)
		data, err := json.Marshal(struct {
			Message Message
			ModelID string
		}{items[i].Value.Message, items[i].Value.ModelID})
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(data)
		items[i].Value.digest = hex.EncodeToString(digest[:])
		if items[i].ID == "" {
			items[i].ID = newID()
		}
	}
	ids := make([]string, len(items))
	pending := make([]QueuedMessage, 0, len(items))
	for i, item := range items {
		ids[i] = item.ID
		w.agent.mu.RLock()
		accepted := false
		conflict := false
		for _, turn := range w.agent.session.checkpoint.Turns {
			if turn.InputID == item.ID {
				accepted = true
				conflict = turn.InputDigest != "" && turn.InputDigest != item.Value.digest
				break
			}
		}
		if slices.Contains(w.agent.session.checkpoint.CancelledInputs, item.ID) {
			accepted = true
		}
		w.agent.mu.RUnlock()
		if conflict {
			return nil, ErrConflict
		}
		if accepted {
			if item.Value.Ack != nil {
				if err := item.Value.Ack(ctx); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := w.agent.inputQueue.Update(item.ID, func(old InputMessage) InputMessage {
			if old.digest != item.Value.digest {
				conflict = true
				return old
			}
			previous, additional := old.Ack, item.Value.Ack
			old.Ack = func(ctx context.Context) error {
				var err error
				if previous != nil {
					err = previous(ctx)
				}
				if additional != nil {
					err = errors.Join(err, additional(ctx))
				}
				return err
			}
			return old
		}); err == nil {
			if conflict {
				return nil, ErrConflict
			}
			continue
		}
		pending = append(pending, item)
	}
	if len(pending) > 0 {
		if _, err := w.agent.inputQueue.EnqueueBatch(ctx, pending); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
