package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
)

// prepareInput validates a user input and returns an independent copy with
// normalized parts and its dedupe digest. The caller's message is not modified.
func (a *Agent) prepareInput(value InputMessage) (InputMessage, error) {
	message := value.Message
	if message.Role != User || len(message.Calls) != 0 || message.ReplyTo != "" {
		return InputMessage{}, ErrInput
	}
	if value.ModelID != "" {
		if _, err := a.model(value.ModelID, ""); err != nil {
			return InputMessage{}, err
		}
	}
	value.Message = clone(message)
	for j, part := range value.Message.Parts {
		normalized, err := normalizePart(part)
		if err != nil {
			return InputMessage{}, err
		}
		value.Message.Parts[j] = normalized
	}
	data, err := json.Marshal(struct {
		Message Message
		ModelID string
	}{value.Message, value.ModelID})
	if err != nil {
		return InputMessage{}, err
	}
	digest := sha256.Sum256(data)
	value.digest = hex.EncodeToString(digest[:])
	return value, nil
}

// agentInput copies producer-owned messages before handing them to the queue.
// It is bound to its Source's lifetime and Session.
type agentInput struct {
	agent   *Agent
	session *Session
	queue   *Queue[InputMessage]
	ctx     context.Context
}

func (w agentInput) Enqueue(ctx context.Context, item QueuedMessage) (string, error) {
	ids, err := w.EnqueueBatch(ctx, []QueuedMessage{item})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}
func (w agentInput) EnqueueBatch(ctx context.Context, items []QueuedMessage) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.ctx.Err() != nil {
		return nil, ErrClosed
	}
	w.agent.inputMu.Lock()
	defer w.agent.inputMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.ctx.Err() != nil {
		return nil, ErrClosed
	}
	items = append([]QueuedMessage(nil), items...)
	for i := range items {
		value, err := w.agent.prepareInput(items[i].Value)
		if err != nil {
			return nil, err
		}
		items[i].Value = value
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
		for _, turn := range w.session.checkpoint.Turns {
			if turn.InputID == item.ID {
				accepted = true
				conflict = turn.InputDigest != "" && turn.InputDigest != item.Value.digest
				break
			}
		}
		if slices.Contains(w.session.checkpoint.CancelledInputs, item.ID) {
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
		if err := w.queue.Update(item.ID, func(old InputMessage) InputMessage {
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
		if _, err := w.queue.EnqueueBatch(ctx, pending); err != nil {
			return nil, err
		}
	}
	return ids, nil
}
