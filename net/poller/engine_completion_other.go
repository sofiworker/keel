//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !aix && !solaris

package poller

// NewCompletionEngine returns ErrNotSupported on platforms without a backend.
func NewCompletionEngine() (CompletionEngine, error) {
	return nil, ErrNotSupported
}
