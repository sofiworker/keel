//go:build windows

package route

import (
	"fmt"
	"math"
	"net"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
)

func listRoutes(family int) ([]Route, error) {
	af := uint16(windows.AF_UNSPEC)
	switch family {
	case 0:
	case 4:
		af = windows.AF_INET
	case 6:
		af = windows.AF_INET6
	default:
		return nil, fmt.Errorf("route: invalid family %d", family)
	}
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(af, &table); err != nil {
		return nil, fmt.Errorf("route: GetIpForwardTable2: %w", err)
	}
	if table == nil {
		return nil, nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	names := interfaceNames()
	out := make([]Route, 0, table.NumEntries)
	// NET_LUID aligns the first row at offset 8, including on Win32.
	rows := unsafe.Slice((*windows.MibIpForwardRow2)(unsafe.Add(unsafe.Pointer(table), 8)), table.NumEntries)
	for _, row := range rows {
		ip := netutil.IP(row.DestinationPrefix.Prefix)
		mask := net.CIDRMask(int(row.DestinationPrefix.PrefixLength), len(ip)*8)
		if ip == nil || mask == nil {
			continue
		}
		gw := netutil.IP(row.NextHop)
		if gw.IsUnspecified() {
			gw = nil
		}
		out = append(out, Route{
			Dst:      &net.IPNet{IP: ip, Mask: mask},
			Gw:       gw,
			IfIndex:  int(row.InterfaceIndex),
			IfName:   names[int(row.InterfaceIndex)],
			Priority: int(row.Metric),
			Protocol: int(row.Protocol),
		})
	}
	return out, nil
}

func addRoute(r Route) error    { return changeRoute(r, "CreateIpForwardEntry2") }
func deleteRoute(r Route) error { return changeRoute(r, "DeleteIpForwardEntry2") }

func changeRoute(r Route, op string) error {
	row, err := routeRow(r)
	if err != nil {
		return err
	}
	if err := netutil.ChangeRow(op, unsafe.Pointer(&row)); err != nil {
		return fmt.Errorf("route: %v via %v on interface %d: %w", r.Dst, r.Gw, row.InterfaceIndex, err)
	}
	return nil
}

func routeRow(r Route) (windows.MibIpForwardRow2, error) {
	var row windows.MibIpForwardRow2
	dst, prefix, gw, err := routeTarget(r)
	if err != nil {
		return row, err
	}
	if r.Table != 0 || r.Src != nil || r.Scope != 0 || r.Type != 0 {
		return row, fmt.Errorf("route: source, scope, table or type: %w", ErrNotSupported)
	}
	if uint64(r.Priority) > math.MaxUint32 || uint64(r.Protocol) > math.MaxUint32 {
		return row, fmt.Errorf("route: invalid metric or protocol")
	}
	if r.IfName != "" || r.IfIndex != 0 {
		iface, err := netutil.Interface(r.IfIndex, r.IfName)
		if err != nil {
			return row, fmt.Errorf("route: %w", err)
		}
		row.InterfaceIndex = uint32(iface.Index)
	} else {
		if gw.IsUnspecified() || gw.IsLinkLocalUnicast() {
			return row, fmt.Errorf("route: interface required for on-link or scoped route")
		}
		var sa windows.Sockaddr
		if len(gw) == net.IPv4len {
			sa = &windows.SockaddrInet4{Addr: [4]byte(gw)}
		} else {
			sa = &windows.SockaddrInet6{Addr: [16]byte(gw)}
		}
		if err := windows.GetBestInterfaceEx(sa, &row.InterfaceIndex); err != nil {
			return row, fmt.Errorf("route: find interface for %s: %w", gw, err)
		}
	}
	row.DestinationPrefix = windows.IpAddressPrefix{Prefix: netutil.Sockaddr(dst, 0), PrefixLength: uint8(prefix)}
	row.NextHop = netutil.Sockaddr(gw, row.InterfaceIndex)
	row.SitePrefixLength = uint8(prefix)
	row.Metric = uint32(r.Priority)
	row.Protocol = uint32(r.Protocol)
	if row.Protocol == 0 {
		row.Protocol = windows.MIB_IPPROTO_NETMGMT
	}
	row.ValidLifetime = math.MaxUint32
	row.PreferredLifetime = math.MaxUint32
	return row, nil
}
