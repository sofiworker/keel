package message

import "github.com/sofiworker/keel/agent/tool"

// Role identifies the origin of a message.
type Role string

const (
	User      Role = "user"
	Assistant Role = "assistant"
	Tool      Role = "tool"
	System    Role = "system"
)

// Message carries text, assistant tool calls, or a tool result linked by ReplyTo.
type Message struct {
	Role    Role
	Text    string
	Calls   []tool.Call
	ReplyTo string
}
