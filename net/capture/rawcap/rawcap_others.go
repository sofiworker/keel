//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !solaris

package rawcap

func openLive(interfaceName string, cfg Config) (Handle, error) {
	return nil, ErrUnsupported
}
