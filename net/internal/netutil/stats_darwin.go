//go:build darwin

package netutil

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	interfaceRIB     = unix.NET_RT_IFLIST2
	interfaceMessage = unix.RTM_IFINFO2
	baudOffset       = int(unsafe.Offsetof(unix.IfMsghdr2{}.Data) + unsafe.Offsetof(unix.IfData64{}.Baudrate))
	txDropOffset     = 0
)
