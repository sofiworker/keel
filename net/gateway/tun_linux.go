//go:build linux

package gateway

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func openTUN(name string) (TUN, error) {
	if strings.ContainsAny(name, "/\x00") {
		return nil, fmt.Errorf("invalid interface name")
	}
	ifr, err := unix.NewIfreq(name)
	if err != nil {
		return nil, err
	}
	ifr.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("TUNSETIFF: %w", err)
	}
	// O_NONBLOCK lets os.File register the device with Go's poller. Close
	// then interrupts a pending Read even when the device is idle.
	return os.NewFile(uintptr(fd), ifr.Name()), nil
}
