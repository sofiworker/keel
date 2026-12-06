package core2

// Session contains conversation state. Agent owns execution and synchronization.
type Session struct {
	checkpoint Checkpoint
}
