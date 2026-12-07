package agent

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type oneSubscription struct{ done bool }

func (s *oneSubscription) Receive(context.Context) (QueuedMessage, error) {
	if s.done {
		return QueuedMessage{}, io.EOF
	}
	s.done = true
	return QueuedMessage{ID: "topic-id", Value: InputMessage{Message: Message{Role: User, Content: "topic"}}}, nil
}
func TestSourceAdapters(t *testing.T) {
	for _, source := range []Source{FileSource{Reader: strings.NewReader(`{"Role":"user","Content":"file"}`)}, TopicSource{Subscription: &oneSubscription{}}} {
		queue := NewQueue[InputMessage](4)
		if err := source.Run(context.Background(), queue); err != nil {
			t.Fatal(err)
		}
		item, ok := queue.TryDequeue()
		if !ok || item.Value.Message.Role != User {
			t.Fatal(item, ok)
		}
	}
}
func TestHTTPSource(t *testing.T) {
	source := NewHTTPSource()
	queue := NewQueue[InputMessage](4)
	source.mu.Lock()
	source.input = queue
	source.mu.Unlock()
	request := httptest.NewRequest("POST", "/", strings.NewReader(`{"ID":"http","Message":{"Role":"user","Content":"hello"}}`))
	writer := httptest.NewRecorder()
	source.ServeHTTP(writer, request)
	if writer.Code != 202 {
		t.Fatal(writer.Code, writer.Body.String())
	}
	item, ok := queue.TryDequeue()
	if !ok || item.ID != "http" {
		t.Fatal(item, ok)
	}
	source.mu.Lock()
	source.input = nil
	source.mu.Unlock()
	source.Close()
	if err := source.Run(context.Background(), queue); err != nil {
		t.Fatal(err)
	}
}

func TestSimpleSourcesAndChanDispatch(t *testing.T) {
	ctx := context.Background()

	t.Run("TextChanSource", func(t *testing.T) {
		ch := make(chan string, 2)
		ch <- "hello"
		ch <- "world"
		close(ch)

		queue := NewQueue[InputMessage](4)
		if err := (TextChanSource{Ch: ch}).Run(ctx, queue); err != nil {
			t.Fatal(err)
		}
		first, ok := queue.TryDequeue()
		if !ok || first.Value.Message.Content != "hello" || first.Value.Message.Role != User {
			t.Fatalf("unexpected first item: %+v ok=%v", first, ok)
		}
		second, ok := queue.TryDequeue()
		if !ok || second.Value.Message.Content != "world" {
			t.Fatalf("unexpected second item: %+v ok=%v", second, ok)
		}
	})

	t.Run("ChanSource", func(t *testing.T) {
		ch := make(chan InputMessage, 1)
		ch <- InputMessage{ModelID: "m2", Message: Message{Role: User, Content: "custom"}}
		close(ch)

		queue := NewQueue[InputMessage](2)
		if err := (ChanSource{Ch: ch}).Run(ctx, queue); err != nil {
			t.Fatal(err)
		}
		item, ok := queue.TryDequeue()
		if !ok || item.Value.ModelID != "m2" || item.Value.Message.Content != "custom" {
			t.Fatalf("unexpected item: %+v ok=%v", item, ok)
		}
	})

	t.Run("PromptsAndMessagesSource", func(t *testing.T) {
		queue := NewQueue[InputMessage](4)
		if err := PromptsSource("p1", "p2").Run(ctx, queue); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"p1", "p2"} {
			item, ok := queue.TryDequeue()
			if !ok || item.Value.Message.Content != want {
				t.Fatalf("expected %q, got %+v ok=%v", want, item, ok)
			}
		}
	})

	t.Run("ChanDispatchWithAgent", func(t *testing.T) {
		agent := newTestAgent(t, ClientFunc(func(_ context.Context, req Request) (Response, error) {
			return final("reply:" + req.Messages[len(req.Messages)-1].Content), nil
		}))
		dispatch := NewChanDispatch(16)
		ch := make(chan string, 1)
		ch <- "ping"
		close(ch)

		if err := agent.Run(ctx, TextChanSource{Ch: ch}, dispatch); err != nil {
			t.Fatal(err)
		}
		dispatch.Close()

		var finished string
		for n := range dispatch.C() {
			if n.Event != nil && n.Event.Kind == "TurnFinished" && n.Event.Message != nil {
				finished = n.Event.Message.Content
			}
		}
		if finished != "reply:ping" {
			t.Fatalf("unexpected reply: %q", finished)
		}
	})
}
