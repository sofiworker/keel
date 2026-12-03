package core

type Input interface {
	QueueMessage(msg Message) error
	ImmediatelyInput(msg Message) error
	CancelMessage(msg Message) error
	ModifyMessage(msg Message) error
	Pop() (Message, error)
}

type InputQueue struct {
}

func (i *InputQueue) QueueMessage(msg Message) error {
	//TODO implement me
	panic("implement me")
}

func (i *InputQueue) ImmediatelyInput(msg Message) error {
	//TODO implement me
	panic("implement me")
}

func (i *InputQueue) CancelMessage(msg Message) error {
	//TODO implement me
	panic("implement me")
}

func (i *InputQueue) ModifyMessage(msg Message) error {
	//TODO implement me
	panic("implement me")
}

func (i *InputQueue) Pop() (Message, error) {
	panic("implement me")
}

func NewInputQueue() *InputQueue {
	return nil
}
