//go:build !linux && !windows

package addr

import (
	"fmt"
	"net"
)

func list(name string) ([]Address, error) {
	var ifaces []net.Interface
	if name != "" {
		iface, err := net.InterfaceByName(name)
		if err != nil {
			return nil, fmt.Errorf("addr: lookup %s: %w", name, err)
		}
		ifaces = []net.Interface{*iface}
	} else {
		all, err := net.Interfaces()
		if err != nil {
			return nil, fmt.Errorf("addr: interfaces: %w", err)
		}
		ifaces = all
	}
	var result []Address
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			return nil, fmt.Errorf("addr: addresses on %s: %w", iface.Name, err)
		}
		for _, raw := range addrs {
			ipnet, ok := raw.(*net.IPNet)
			if !ok {
				continue
			}
			a := Address{IfIndex: iface.Index, IfName: iface.Name, IPNet: ipnet}
			switch {
			case ipnet.IP.IsLoopback():
				a.Scope = 1
			case ipnet.IP.IsLinkLocalUnicast():
				a.Scope = 2
			}
			result = append(result, a)
		}
	}
	return result, nil
}
