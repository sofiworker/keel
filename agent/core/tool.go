package core

type Tool interface {
	Name() string
	Version() string
	Description() string
	Author() string
	Usage() string
	IsStream() bool
	ShouldAuth() bool
}

type toolset struct {
	set []Tool
}
