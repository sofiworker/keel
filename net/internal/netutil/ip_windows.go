//go:build windows

package netutil

import (
	"fmt"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Sockaddr encodes a normalized IPv4 or IPv6 address as SOCKADDR_INET.
func Sockaddr(ip net.IP, index uint32) windows.RawSockaddrInet {
	var sa windows.RawSockaddrInet
	if ip4 := ip.To4(); ip4 != nil {
		sa.Family = windows.AF_INET
		copy((*windows.RawSockaddrInet4)(unsafe.Pointer(&sa)).Addr[:], ip4)
	} else if ip6 := ip.To16(); ip6 != nil {
		sa.Family = windows.AF_INET6
		v6 := (*windows.RawSockaddrInet6)(unsafe.Pointer(&sa))
		copy(v6.Addr[:], ip6)
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			v6.Scope_id = index
		}
	}
	return sa
}

// IP copies the address before its native table is released.
func IP(sa windows.RawSockaddrInet) net.IP {
	switch sa.Family {
	case windows.AF_INET:
		return (*windows.RawSockaddrInet4)(unsafe.Pointer(&sa)).Addr[:]
	case windows.AF_INET6:
		return (*windows.RawSockaddrInet6)(unsafe.Pointer(&sa)).Addr[:]
	}
	return nil
}

var ipHelper = windows.NewLazySystemDLL("iphlpapi.dll")

// ChangeRow invokes a NETIOAPI row operation. Its return value is the status
// code, independent of the calling thread's last error.
func ChangeRow(name string, row unsafe.Pointer) error {
	op := ipHelper.NewProc(name)
	if err := op.Find(); err != nil {
		return fmt.Errorf("resolve %s: %w", name, err)
	}
	status, _, _ := op.Call(uintptr(row))
	if status != 0 {
		return fmt.Errorf("%s: %w", name, windows.Errno(status))
	}
	return nil
}
