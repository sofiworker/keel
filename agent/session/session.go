package session

import (
	"slices"

	"github.com/sofiworker/keel/agent/message"
)

// Session records a conversation in message order. Its zero value is ready to use.
// The caller owns the session and serializes changes to it.
type Session struct {
	messages []message.Message
}

// Append records a copy of a message.
func (s *Session) Append(value message.Message) {
	value.Calls = slices.Clone(value.Calls)
	s.messages = append(s.messages, value)
}

// History returns a snapshot that callers may edit.
func (s Session) History() []message.Message {
	history := slices.Clone(s.messages)
	for index := range history {
		history[index].Calls = slices.Clone(history[index].Calls)
	}
	return history
}
