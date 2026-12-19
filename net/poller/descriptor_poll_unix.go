//go:build aix || solaris

package poller

import "golang.org/x/sys/unix"

type pollHandle = int32
type pollFD = unix.PollFd

const (
	pollIn    = unix.POLLIN
	pollOut   = unix.POLLOUT
	pollHup   = unix.POLLHUP
	pollError = unix.POLLERR | unix.POLLNVAL
)

func waitDescriptors(fds []pollFD, timeout int) (int, error) {
	for {
		n, err := unix.Poll(fds, timeout)
		if err != unix.EINTR {
			return n, err
		}
	}
}

func setNonblock(fd int) error { return unix.SetNonblock(fd, true) }

func newWakePair() (int, int, error) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		return 0, 0, err
	}
	for _, fd := range fds {
		unix.CloseOnExec(fd)
		if err := setNonblock(fd); err != nil {
			closeWakePair(fds[0], fds[1])
			return 0, 0, err
		}
	}
	return fds[0], fds[1], nil
}
func closeWakePair(r, w int) {
	_ = unix.Close(r)
	_ = unix.Close(w)
}
