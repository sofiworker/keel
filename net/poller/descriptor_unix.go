//go:build darwin || freebsd || netbsd || openbsd || dragonfly || aix || solaris

package poller

import "golang.org/x/sys/unix"

func wouldBlock(err error) bool { return err == unix.EAGAIN || err == unix.EWOULDBLOCK }

func descriptorIO(fd int, b []byte, write bool) (int, error) {
	for {
		var n int
		var err error
		if write {
			n, err = unix.Write(fd, b)
		} else {
			n, err = unix.Read(fd, b)
		}
		if err != unix.EINTR {
			return max(0, n), err
		}
	}
}
