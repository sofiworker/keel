package core

import "sync"

type Context struct {
	msgRW    sync.RWMutex
	msgList  []*Message
	compact  *Compact
	msgQueue chan *Message
	t        *Token
}

func (c *Context) LoadHistory(source Source) error {
	message, err := source.GetMessage()
	if err != nil {
		return err
	}
	c.msgList = message
	return nil
}

func (c *Context) AutoCompact() {
	c.msgRW.RLock()
	messages, err := c.compact.Compact(c.msgList)
	if err != nil {
		c.msgRW.RUnlock()
		return
	}
	c.msgRW.RUnlock()
	c.msgRW.Lock()
	c.msgList = messages
	c.msgRW.Unlock()

	c.t.Estimate(c.msgList...)
}

func (c *Context) PushMsg(msg *Message) {
	c.t.Estimate(msg)
	c.msgQueue <- msg
}
