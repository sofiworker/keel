//go:build openbsd

package forward

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// SpliceCopy uses OpenBSD's SO_SPLICE to relay a TCP stream in the kernel.
// A kernel that declines the initial splice can still use the TCP copy path.
func SpliceCopy(dst, src *net.TCPConn, chunk int) (int64, error) {
	in, err := src.SyscallConn()
	if err != nil {
		return 0, err
	}
	out, err := dst.SyscallConn()
	if err != nil {
		return 0, err
	}
	var attachErr error
	err = in.Control(func(from uintptr) {
		if err := out.Control(func(to uintptr) {
			attachErr = unix.SetsockoptInt(int(from), unix.SOL_SOCKET, unix.SO_SPLICE, int(to))
		}); err != nil {
			attachErr = err
		}
	})
	if err != nil {
		return 0, err
	}
	if attachErr != nil {
		return copyTCP(dst, src, chunk)
	}

	// A spliced socket becomes readable when the splice ends. Poll once
	// before waiting so an EOF that raced with registration is observed.
	var waitErr error
	err = in.Read(func(fd uintptr) bool {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			n, pollErr := unix.Poll(fds, 0)
			if pollErr == unix.EINTR {
				continue
			}
			waitErr = pollErr
			return n > 0 || pollErr != nil
		}
	})
	if err == nil {
		err = waitErr
	}
	var count uint64
	var statusErr error
	controlErr := in.Control(func(fd uintptr) {
		if err != nil {
			_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SPLICE, -1)
		}
		count, statusErr = unix.GetsockoptUint64(int(fd), unix.SOL_SOCKET, unix.SO_SPLICE)
		if statusErr == nil && err == nil {
			code, e := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_ERROR)
			if e != nil {
				statusErr = e
			} else if code != 0 {
				statusErr = unix.Errno(code)
			}
		}
	})
	if err != nil {
		return int64(count), err
	}
	if controlErr != nil {
		return int64(count), controlErr
	}
	if statusErr != nil {
		return int64(count), fmt.Errorf("forward: splice status: %w", statusErr)
	}
	return int64(count), nil
}
