package core

type Role string

const (
	System    Role = "system"
	User      Role = "user"
	Assistant Role = "assistant"
	Tools     Role = "tool"
)

type Message struct {
	Role     Role
	Content  string
	Metadata Metadata
}

type Metadata struct {
	Input       int64
	Output      int64
	Cache       int64
	CacheCreate int64
}

func (m *Message) Cancel() bool {
	return false
}

func (m *Message) IsTool() bool {
	return false
}
