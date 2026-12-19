//go:build linux || windows || darwin || freebsd || netbsd || openbsd || dragonfly || aix || solaris

package poller

// entry 是单个 fd 的注册项；读写兴趣与处理器独立。
// entry is one registered fd; read and write interests/handlers are independent.
type entry struct {
	fd     int
	read   bool
	write  bool
	readH  Handler
	writeH Handler
}

// dispatch 按事件类型分发到对应处理器。
// dispatch routes the event to the matching handlers.
func (e *entry) dispatch(ev Event) {
	if ev.Hup || ev.Err != nil {
		ev.Readable, ev.Writable = true, true
	}
	if ev.Readable && e.readH != nil {
		e.readH(ev)
	}
	if ev.Writable && e.writeH != nil {
		e.writeH(ev)
	}
}
