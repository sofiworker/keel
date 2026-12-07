package agent

// Session contains conversation state. Agent owns execution and synchronization.
type Session struct {
	checkpoint Checkpoint
}
