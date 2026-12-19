//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package netinfo

// Connections reports a missing connection data source.
func Connections() ([]ConnInfo, error) {
	return nil, ErrNotSupported
}

// IOCounters reports a missing interface data source.
func IOCounters() ([]IOCountersStat, error) {
	return nil, ErrNotSupported
}

// ProtoCounters reports a missing protocol data source.
func ProtoCounters() (map[string]uint64, error) {
	return nil, ErrNotSupported
}
