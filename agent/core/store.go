package core

type Store interface {
	MessageStore(message Message) error
}

type SessionStore interface {
	SessionStore(session *Session) error
	GetSession(session *Session) error
}
