//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package poller

import "golang.org/x/sys/unix"

// Called with the engine lock held so Close cannot recycle the pipe during a
// wake. A full nonblocking pipe already has a notification queued.
func signalPipe(fd int) error {
	for {
		_, err := unix.Write(fd, []byte{1})
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			return nil
		default:
			return err
		}
	}
}
