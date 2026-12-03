package core

type Source interface {
	GetMessage() ([]*Message, error)
}
