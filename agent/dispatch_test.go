package agent

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestNotificationBufferPush(t *testing.T) {
	event := Notification{Event: &Event{Kind: "TurnFinished"}}
	delta := Notification{Delta: &Delta{Content: "x"}}
	tests := []struct {
		name   string
		limit  int
		pushes []Notification
		want   []bool
	}{
		{name: "events beyond limit are kept", limit: 1, pushes: []Notification{event, event, event}, want: []bool{true, true, true}},
		{name: "deltas beyond limit are dropped", limit: 2, pushes: []Notification{delta, delta, delta}, want: []bool{true, true, false}},
		{name: "events do not count toward delta limit", limit: 1, pushes: []Notification{event, event, delta, delta, event}, want: []bool{true, true, true, false, true}},
		{name: "minimum limit", limit: 0, pushes: []Notification{delta, delta}, want: []bool{true, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buffer := newNotificationBuffer(tt.limit)
			for i, notification := range tt.pushes {
				if got := buffer.push(notification); got != tt.want[i] {
					t.Fatalf("push %d = %v, want %v", i, got, tt.want[i])
				}
			}
		})
	}
}

func TestNotificationBufferPopOrderAndClose(t *testing.T) {
	ctx := context.Background()
	buffer := newNotificationBuffer(1)
	first := Notification{Delta: &Delta{Content: "a"}}
	second := Notification{Event: &Event{Kind: "TurnFinished"}}
	buffer.push(first)
	buffer.push(second)
	for _, want := range []Notification{first, second} {
		got, err := buffer.pop(ctx)
		if err != nil || got != want {
			t.Fatalf("pop = %+v, %v; want %+v", got, err, want)
		}
	}
	// A popped delta frees room for the next one.
	if !buffer.push(first) {
		t.Fatal("delta rejected after drain")
	}
	buffer.close()
	if buffer.push(second) {
		t.Fatal("closed buffer accepted a notification")
	}
	if got, err := buffer.pop(ctx); err != nil || got != first {
		t.Fatalf("pending item after close = %+v, %v", got, err)
	}
	if _, err := buffer.pop(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("drained pop = %v, want %v", err, io.EOF)
	}
}

func TestNotificationBufferPopWaits(t *testing.T) {
	buffer := newNotificationBuffer(1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := buffer.pop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pop on empty buffer = %v, want %v", err, context.DeadlineExceeded)
	}
	want := Notification{Event: &Event{Kind: "TurnStarted"}}
	go func() {
		time.Sleep(10 * time.Millisecond)
		buffer.push(want)
	}()
	got, err := buffer.pop(context.Background())
	if err != nil || got != want {
		t.Fatalf("pop = %+v, %v; want %+v", got, err, want)
	}
}
