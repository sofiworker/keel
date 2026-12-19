//go:build netbsd || openbsd || dragonfly

package netutil

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	interfaceRIB     = unix.NET_RT_IFLIST
	interfaceMessage = unix.RTM_IFINFO
	baudOffset       = int(unsafe.Offsetof(unix.IfMsghdr{}.Data) + unsafe.Offsetof(unix.IfData{}.Baudrate))
)

var txDropOffset = map[string]int{"openbsd": baudOffset + 11*8, "dragonfly": baudOffset + 13*8}[runtime.GOOS]
