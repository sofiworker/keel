//go:build freebsd || netbsd || openbsd || dragonfly

package gateway

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func openTUN(name string) (TUN, error) {
	suffix, ok := strings.CutPrefix(name, "tun")
	if _, err := strconv.ParseUint(suffix, 10, 31); !ok || err != nil {
		return nil, fmt.Errorf("expected tunN")
	}
	fd, err := unix.Open("/dev/"+name, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	// OpenBSD always prepends an address family. The other BSDs expose
	// TUNSIFHEAD = _IOW('t', 96, int) to opt in to dual-stack framing.
	if runtime.GOOS != "openbsd" {
		const tunSetHead = 0x80047460
		if err := unix.IoctlSetPointerInt(fd, tunSetHead, 1); err != nil {
			_ = unix.Close(fd)
			return nil, fmt.Errorf("TUNSIFHEAD: %w", err)
		}
	}
	return &framedTUN{TUN: os.NewFile(uintptr(fd), name)}, nil
}
