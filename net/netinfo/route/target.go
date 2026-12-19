//go:build windows || darwin || freebsd || netbsd || openbsd || dragonfly

package route

import (
	"fmt"
	"net"

	"github.com/sofiworker/keel/net/internal/netutil"
)

func interfaceNames() map[int]string {
	names := make(map[int]string)
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		names[iface.Index] = iface.Name
	}
	return names
}

// A gateway without a destination denotes a default route. An omitted next
// hop denotes a directly attached destination of the same family.
func routeTarget(r Route) (net.IP, int, net.IP, error) {
	var gw net.IP
	if r.Gw != nil {
		gw = r.Gw.To4()
		if gw == nil {
			gw = r.Gw.To16()
		}
		if gw == nil {
			return nil, 0, nil, fmt.Errorf("route: invalid gateway")
		}
	}
	if r.Dst == nil {
		if gw == nil || gw.IsUnspecified() {
			return nil, 0, nil, fmt.Errorf("route: missing destination or gateway")
		}
		return make(net.IP, len(gw)), 0, gw, nil
	}
	ip, prefix, err := netutil.Prefix(r.Dst)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("route: %w", err)
	}
	if gw == nil {
		gw = make(net.IP, len(ip))
	}
	if len(gw) != len(ip) {
		return nil, 0, nil, fmt.Errorf("route: destination and gateway families differ")
	}
	return ip.Mask(r.Dst.Mask), prefix, gw, nil
}
