//go:build !linux

package forward

import (
	"io"
	"net"
)

func copyTCP(dst, src *net.TCPConn, chunk int) (int64, error) {
	if chunk <= 0 {
		return io.Copy(dst, src)
	}
	// TCPConn implements ReaderFrom and WriterTo, which otherwise bypass
	// CopyBuffer's supplied buffer and silently ignore the chunk size.
	return io.CopyBuffer(struct{ io.Writer }{dst}, struct{ io.Reader }{src}, make([]byte, chunk))
}
