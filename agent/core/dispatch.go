package core

import "os"

type Dispatch interface {
	Message(message Message) error
}

type fileDispatch struct {
	f *os.File
}

func (dispatch *fileDispatch) Message(message Message) error {
	return nil
}
