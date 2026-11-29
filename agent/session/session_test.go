package session_test

import (
	"testing"

	"github.com/sofiworker/keel/agent/message"
	"github.com/sofiworker/keel/agent/session"
	"github.com/sofiworker/keel/agent/tool"
)

func TestSessionHistoryOwnsCalls(t *testing.T) {
	var s session.Session
	calls := []tool.Call{{ID: "original"}}
	s.Append(message.Message{Role: message.Assistant, Calls: calls})
	calls[0].ID = "edited input"

	history := s.History()
	if history[0].Calls[0].ID != "original" {
		t.Fatal("changing the input changed session history")
	}
	history[0].Calls[0].ID = "edited snapshot"
	if s.History()[0].Calls[0].ID != "original" {
		t.Fatal("changing a snapshot changed session history")
	}
}
