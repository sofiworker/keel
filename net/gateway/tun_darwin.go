//go:build darwin

package gateway

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func openTUN(name string) (TUN, error) {
	const (
		sysprotoControl = 2
		utunOptIfname   = 2
	)
	var unit uint32
	if name != "" && name != "utun" {
		suffix, ok := strings.CutPrefix(name, "utun")
		n, err := strconv.ParseUint(suffix, 10, 31)
		if !ok || err != nil {
			return nil, fmt.Errorf("expected utun or utunN")
		}
		unit = uint32(n) + 1
	}
	fd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, sysprotoControl)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	fail := func(err error) (TUN, error) { _ = unix.Close(fd); return nil, err }
	var info unix.CtlInfo
	copy(info.Name[:], "com.apple.net.utun_control")
	if err := unix.IoctlCtlInfo(fd, &info); err != nil {
		return fail(fmt.Errorf("utun control: %w", err))
	}
	if err := unix.Connect(fd, &unix.SockaddrCtl{ID: info.Id, Unit: unit}); err != nil {
		return fail(fmt.Errorf("connect utun: %w", err))
	}
	actual, err := unix.GetsockoptString(fd, sysprotoControl, utunOptIfname)
	if err != nil {
		return fail(fmt.Errorf("utun name: %w", err))
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail(err)
	}
	return &framedTUN{TUN: os.NewFile(uintptr(fd), strings.TrimRight(actual, "\x00"))}, nil
}
