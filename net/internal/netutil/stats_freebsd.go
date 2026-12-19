//go:build freebsd

package netutil

import "golang.org/x/sys/unix"

// Modern FreeBSD if_data has 32-bit MTU and metric. The exported x/sys
// IfData type retains the pre-FreeBSD 11 layout for compatibility.
const (
	interfaceRIB     = unix.NET_RT_IFLIST
	interfaceMessage = unix.RTM_IFINFO
	baudOffset       = 16 + 16
	txDropOffset     = baudOffset + 11*8
)
