//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package addr

func add(Address) error {
	return ErrNotSupported
}

func deleteAddr(Address) error {
	return ErrNotSupported
}
