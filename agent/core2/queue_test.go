package core2

import (
	"context"
	"errors"
	"io"
	"testing"
)

func TestQueue(t *testing.T) {
	ctx := context.Background()
	queue := NewQueue[string](4)
	ids, err := queue.EnqueueBatch(ctx, []QueueItem[string]{{ID: "a", Value: "a"}, {ID: "b", Priority: Next, Value: "b"}, {ID: "c", Priority: Immediate, Value: "c"}, {ID: "d", Priority: Next, Value: "d"}})
	if err != nil || len(ids) != 4 {
		t.Fatal(ids, err)
	}
	if err := queue.Replace("b", "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Remove("d"); err != nil {
		t.Fatal(err)
	}
	queue.Close()
	items, err := queue.DequeueBatch(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"c", "B", "a"} {
		if items[i].Value != want {
			t.Fatal(items)
		}
	}
	if _, err := queue.Dequeue(ctx); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, QueueItem[string]{}); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := queue.Replace("b", "x"); !errors.Is(err, ErrMessageNotPending) {
		t.Fatal(err)
	}
}
func TestQueueCapacityAndCancel(t *testing.T) {
	queue := NewQueue[int](1)
	ctx := context.Background()
	if _, err := queue.EnqueueBatch(ctx, []QueueItem[int]{{}, {}}); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, QueueItem[int]{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := queue.Enqueue(cancelled, QueueItem[int]{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, QueueItem[int]{ID: "a"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := queue.TryEnqueue(QueueItem[int]{}); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	if item, ok := queue.Peek(); !ok || item.ID != "a" {
		t.Fatal(item, ok)
	}
}
