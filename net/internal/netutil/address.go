// Package netutil contains shared validation for platform network backends.
package netutil

import (
	"fmt"
	"net"
)

// Prefix normalizes the IP width without discarding the host bits of an alias.
func Prefix(n *net.IPNet) (net.IP, int, error) {
	if n == nil {
		return nil, 0, fmt.Errorf("missing network prefix")
	}
	ip := n.IP.To4()
	if ip == nil {
		ip = n.IP.To16()
	}
	ones, bits := n.Mask.Size()
	if ip == nil || bits != len(ip)*8 {
		return nil, 0, fmt.Errorf("invalid address or prefix mask %v", n)
	}
	return ip, ones, nil
}

// Interface checks both identifiers when both are supplied. A stale index
// must never redirect an address or route change to a different interface.
func Interface(index int, name string) (*net.Interface, error) {
	if index < 0 || index == 0 && name == "" {
		return nil, fmt.Errorf("interface name or positive index is required")
	}
	var iface *net.Interface
	var err error
	if name != "" {
		iface, err = net.InterfaceByName(name)
	} else {
		iface, err = net.InterfaceByIndex(index)
	}
	if err != nil {
		return nil, fmt.Errorf("lookup interface %q (index %d): %w", name, index, err)
	}
	if index != 0 && iface.Index != index {
		return nil, fmt.Errorf("interface %q has index %d, want %d", name, iface.Index, index)
	}
	return iface, nil
}
