package core2

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

type InputMessage struct {
	Message Message
	ModelID string
	Ack     func(context.Context) error
	digest  string
}
type QueuedMessage = QueueItem[InputMessage]
type InputWriter = QueueWriter[InputMessage]
type Source interface {
	Run(context.Context, InputWriter) error
}
type SourceFunc func(context.Context, InputWriter) error

func (f SourceFunc) Run(ctx context.Context, input InputWriter) error { return f(ctx, input) }

// FileSource reads a stream of JSON messages. It does not close the supplied reader.
type FileSource struct{ Reader io.Reader }

func (s FileSource) Run(ctx context.Context, input InputWriter) error {
	if s.Reader == nil {
		return ErrConfig
	}
	decoder := json.NewDecoder(s.Reader)
	for {
		var msg Message
		if err := decoder.Decode(&msg); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if _, err := input.Enqueue(ctx, QueuedMessage{Value: InputMessage{Message: msg}}); err != nil {
			return err
		}
	}
}

type Subscription interface {
	Receive(context.Context) (QueuedMessage, error)
}
type TopicSource struct{ Subscription Subscription }

func (s TopicSource) Run(ctx context.Context, input InputWriter) error {
	if s.Subscription == nil {
		return ErrConfig
	}
	for {
		item, err := s.Subscription.Receive(ctx)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if _, err := input.Enqueue(ctx, item); err != nil {
			return err
		}
	}
}

// HTTPSource is a per-session handler. Run attaches the session's queue.
type HTTPSource struct {
	mu    sync.RWMutex
	input InputWriter
	done  chan struct{}
	once  sync.Once
}

func NewHTTPSource() *HTTPSource { return &HTTPSource{done: make(chan struct{})} }
func (s *HTTPSource) Run(ctx context.Context, input InputWriter) error {
	s.mu.Lock()
	if s.input != nil {
		s.mu.Unlock()
		return ErrSessionBusy
	}
	s.input = input
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.input = nil; s.mu.Unlock() }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return nil
	}
}
func (s *HTTPSource) Close() { s.once.Do(func() { close(s.done) }) }
func (s *HTTPSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	input := s.input
	s.mu.RUnlock()
	if input == nil {
		http.Error(w, ErrSessionNotRunning.Error(), http.StatusServiceUnavailable)
		return
	}
	var body struct {
		ID       string
		Priority Priority
		Message  Message
		ModelID  string
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := decoder.Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, err := input.Enqueue(r.Context(), QueuedMessage{ID: body.ID, Priority: body.Priority, Value: InputMessage{Message: body.Message, ModelID: body.ModelID}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, id)
}
