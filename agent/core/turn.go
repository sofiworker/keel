package core

import "time"

type Turn struct {
	startTime time.Time
	endTime   time.Time
	message   *Message
	c         *Client
	d         Dispatch
	v         Venv
}

func NewTurn() *Turn {
	return &Turn{
		startTime: time.Now(),
		c:         NewClient(),
	}
}

func (t *Turn) Run() error {
	if t.startTime.IsZero() {
		t.startTime = time.Now()
	}
	defer func() {
		t.endTime = time.Now()
	}()
	for {
		if t.message == nil {
			return nil
		}
		send, err := t.c.Send(t.message)
		if err != nil {
			return err
		}
		err = t.d.Message(send)
		if err != nil {
			return err
		}
		// 这里应该是一个消息的分发或者switch
		if send.IsTool() {
			if t.v != nil {
				// exec, err := t.v.Exec("", "")
				// if err != nil {
				// 	return err
				// }
			}
		}
	}
	// return nil
}

func (t *Turn) Push(m *Message) error {
	t.message = m
	return nil
}
