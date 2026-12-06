package core

import "testing"

func TestName(t *testing.T) {
	t.Skip("legacy core draft is not implemented; see agent/core2")
	agent := NewAgent()
	go agent.Run()
	//agent.
}
