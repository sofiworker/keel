//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows && !aix && !solaris

package poller

// NewEngine 在当前平台返回 ErrNotSupported。
// NewEngine returns ErrNotSupported on this platform.
func NewEngine(opts ...EngineOption) (EventEngine, error) {
	_ = opts
	return nil, ErrNotSupported
}
