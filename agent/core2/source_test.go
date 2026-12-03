package core2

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
