//go:build !linux && !openbsd

package forward

import "net"

// SpliceCopy relays a TCP stream through the Go network poller. The caller
// may use CloseWrite on dst after EOF to propagate a half-close.
func SpliceCopy(dst, src *net.TCPConn, chunk int) (int64, error) {
	return copyTCP(dst, src, chunk)
}
