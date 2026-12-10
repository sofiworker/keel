package agent

import (
	"context"
	"io"
	"sync"
)

type Priority uint8

const (
	Normal Priority = iota
	Next
	Immediate
)

type QueueItem[T any] struct {
	ID       string
	Priority Priority
	Value    T
}
type QueueWriter[T any] interface {
	Enqueue(context.Context, QueueItem[T]) (string, error)
	EnqueueBatch(context.Context, []QueueItem[T]) ([]string, error)
}
type QueueReader[T any] interface {
	Dequeue(context.Context) (QueueItem[T], error)
	DequeueBatch(context.Context, int) ([]QueueItem[T], error)
}

// Queue owns the items, but ownership of Value's referenced memory transfers
// between caller and consumer. Producers must not mutate values after enqueue.
type Queue[T any] struct {
	mu       sync.Mutex
	items    []QueueItem[T]
	capacity int
	closed   bool
	changed  chan struct{}
}

func NewQueue[T any](capacity int) *Queue[T] {
	if capacity < 1 {
		capacity = 64
	}
	return &Queue[T]{capacity: capacity, changed: make(chan struct{})}
}
func (q *Queue[T]) signal() { close(q.changed); q.changed = make(chan struct{}) }
func (q *Queue[T]) Changed() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.changed
}
func (q *Queue[T]) Enqueue(ctx context.Context, item QueueItem[T]) (string, error) {
	ids, err := q.EnqueueBatch(ctx, []QueueItem[T]{item})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}
func (q *Queue[T]) EnqueueBatch(ctx context.Context, items []QueueItem[T]) ([]string, error) {
	if len(items) > q.capacity {
		return nil, ErrQueueFull
	}
	items = append([]QueueItem[T](nil), items...)
	ids := make([]string, len(items))
	seen := make(map[string]bool)
	for i := range items {
		if items[i].Priority > Immediate {
			return nil, ErrInput
		}
		if items[i].ID == "" {
			items[i].ID = newID()
		}
		if seen[items[i].ID] {
			return nil, ErrConflict
		}
		seen[items[i].ID] = true
		ids[i] = items[i].ID
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return nil, ErrClosed
		}
		for _, item := range q.items {
			if seen[item.ID] {
				q.mu.Unlock()
				return nil, ErrConflict
			}
		}
		if len(q.items)+len(items) <= q.capacity {
			q.items = append(q.items, items...)
			q.signal()
			q.mu.Unlock()
			return ids, nil
		}
		changed := q.changed
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
func (q *Queue[T]) index() int {
	best := -1
	for i := range q.items {
		if best < 0 || q.items[i].Priority > q.items[best].Priority {
			best = i
		}
	}
	return best
}
func (q *Queue[T]) Peek() (QueueItem[T], bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index()
	if i < 0 {
		return QueueItem[T]{}, false
	}
	return q.items[i], true
}
func (q *Queue[T]) TryDequeue() (QueueItem[T], bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := q.index()
	if i < 0 {
		return QueueItem[T]{}, false
	}
	item := q.items[i]
	q.items = append(q.items[:i], q.items[i+1:]...)
	q.signal()
	return item, true
}
func (q *Queue[T]) Dequeue(ctx context.Context) (QueueItem[T], error) {
	items, err := q.DequeueBatch(ctx, 1)
	if err != nil {
		return QueueItem[T]{}, err
	}
	return items[0], nil
}
func (q *Queue[T]) DequeueBatch(ctx context.Context, limit int) ([]QueueItem[T], error) {
	if limit < 1 {
		return nil, ErrInput
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		changed := q.Changed()
		var result []QueueItem[T]
		for len(result) < limit {
			item, ok := q.TryDequeue()
			if !ok {
				break
			}
			result = append(result, item)
		}
		if len(result) > 0 {
			return result, nil
		}
		if q.Drained() {
			return nil, io.EOF
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
func (q *Queue[T]) Replace(id string, value T) error {
	return q.Update(id, func(T) T { return value })
}
func (q *Queue[T]) Update(id string, update func(T) T) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.items {
		if q.items[i].ID == id {
			q.items[i].Value = update(q.items[i].Value)
			q.signal()
			return nil
		}
	}
	return ErrMessageNotPending
}
func (q *Queue[T]) Remove(id string) (QueueItem[T], error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, item := range q.items {
		if item.ID == id {
			q.items = append(q.items[:i], q.items[i+1:]...)
			q.signal()
			return item, nil
		}
	}
	return QueueItem[T]{}, ErrMessageNotPending
}
func (q *Queue[T]) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		q.closed = true
		q.signal()
	}
}

// reopen accepts new items again while keeping the items still pending.
func (q *Queue[T]) reopen() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		q.closed = false
		q.signal()
	}
}
func (q *Queue[T]) Drained() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closed && len(q.items) == 0
}
func (q *Queue[T]) Items() []QueueItem[T] {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]QueueItem[T](nil), q.items...)
}
func (q *Queue[T]) TryEnqueue(item QueueItem[T]) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrClosed
	}
	if item.Priority > Immediate {
		return ErrInput
	}
	for _, existing := range q.items {
		if item.ID != "" && existing.ID == item.ID {
			return ErrConflict
		}
	}
	if len(q.items) >= q.capacity {
		return ErrQueueFull
	}
	if item.ID == "" {
		item.ID = newID()
	}
	q.items = append(q.items, item)
	q.signal()
	return nil
}
