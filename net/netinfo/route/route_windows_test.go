//go:build windows

package route

import (
	"net"
	"testing"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
)

func TestWindowsRouteRow(t *testing.T) {
	if unsafe.Sizeof(windows.MibIpForwardRow2{}) != 104 {
		t.Fatal("unexpected MIB_IPFORWARD_ROW2 layout")
	}
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) == 0 {
		t.Fatalf("interfaces: %v", err)
	}
	r := Route{IfName: ifaces[0].Name, Dst: parseCIDR("192.0.2.0/24"), Priority: 42}
	row, err := routeRow(r)
	if err != nil || row.InterfaceIndex != uint32(ifaces[0].Index) ||
		row.Metric != 42 || row.Protocol != windows.MIB_IPPROTO_NETMGMT ||
		row.DestinationPrefix.PrefixLength != 24 || !netutil.IP(row.NextHop).IsUnspecified() {
		t.Fatalf("on-link: %+v %v", row, err)
	}
	r.Dst = nil
	r.Gw = net.ParseIP("fe80::1")
	row, err = routeRow(r)
	if err != nil || row.DestinationPrefix.PrefixLength != 0 || !netutil.IP(row.NextHop).Equal(r.Gw) {
		t.Fatalf("default: %+v %v", row, err)
	}
	r.Priority = -1
	if _, err := routeRow(r); err == nil {
		t.Fatal("negative metric")
	}
}

func TestRouteRowLookup(t *testing.T) {
	routes, err := List(0)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, r := range routes {
		if !r.Dst.IP.IsLoopback() {
			continue
		}
		row, err := routeRow(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.GetIpForwardEntry2(&row); err != nil {
			t.Fatalf("loopback route query: %v", err)
		}
		if row.Metric != uint32(r.Priority) {
			t.Fatalf("metric=%d, want %d", row.Metric, r.Priority)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no loopback routes")
	}
}
