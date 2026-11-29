package tool

// Definition is the tool description sent to the model. InputSchema is JSON.
type Definition struct {
	Name        string
	Description string
	InputSchema string
}

// Call is a model request to invoke a tool. Arguments contains the JSON payload.
type Call struct {
	ID        string
	Name      string
	Arguments string
}
