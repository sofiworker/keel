//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package gateway

func openTUN(string) (TUN, error) { return nil, ErrTUNUnsupported }
