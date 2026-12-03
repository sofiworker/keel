package core

type Compact struct {
}

func NewCompact() *Compact {
	return &Compact{}
}

func (c *Compact) Compact(msgs []*Message) ([]*Message, error) {
	return nil, nil
}
