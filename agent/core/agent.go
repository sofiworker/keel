package core

import "github.com/sofiworker/keel/agent/id"

type Agent struct {
	id         string
	session    *Session
	inputQueue Input
	errHandler func(error)
	context    *Context
	dispatch   Dispatch
	venv       Venv
	model      Model
	client     Client
}

func NewAgent() *Agent {
	idNumber := id.NewV7()
	return &Agent{
		id:         idNumber,
		session:    &Session{},
		inputQueue: NewInputQueue(),
		errHandler: func(error) {},
		context:    &Context{},
		model:      Model{},
		client:     Client{},
	}
}

func (a *Agent) Run() {
	isNewSession := false
	if a.session == nil {
		a.session = NewSession()
		isNewSession = true
	}
	for {
		if !isNewSession {
			//a.context
			// 加载上下文
		}
		pop, err := a.inputQueue.Pop()
		if err != nil {
			a.errHandler(err)
			break
		}
		if pop.Cancel() {
			continue
		}
		t := NewTurn()
		t.message = &pop
		err = t.Run()
		if err != nil {
			a.errHandler(err)
		}
		err = a.session.Push(t)
		if err != nil {
			a.errHandler(err)
			break
		}

	}
}

func (a *Agent) Push(msg Message) error {
	return a.inputQueue.QueueMessage(msg)
}
