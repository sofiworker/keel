package core

type Token struct {
}

func NewToken() *Token {
	return &Token{}
}

func (t *Token) Estimate(msg ...*Message) int64 {
	return 0
}
