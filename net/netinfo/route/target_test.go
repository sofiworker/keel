//go:build windows || darwin || freebsd || netbsd || openbsd || dragonfly

package route

import (
	"net"
	"testing"
)

func TestRouteTarget(t *testing.T) {
	for _, ip := range []string{"192.0.2.1", "2001:db8::a"} {
		dst, prefix, gw, err := routeTarget(Route{Gw: net.ParseIP(ip)})
		if err != nil || !dst.IsUnspecified() || prefix != 0 || !gw.Equal(net.ParseIP(ip)) || len(dst) != len(gw) {
			t.Fatalf("default: %s/%d %v %v", dst, prefix, gw, err)
		}
	}
	for _, r := range []Route{{}, {Gw: net.IP{1}}, {Dst: parseCIDR("::/0"), Gw: net.IPv4zero}, {Dst: &net.IPNet{IP: net.IPv4zero}}} {
		if _, _, _, err := routeTarget(r); err == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestRouteListFamily(t *testing.T) {
	if _, err := List(123); err == nil {
		t.Fatal("accepted invalid family")
	}
	for _, family := range []int{0, 4, 6} {
		routes, err := List(family)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range routes {
			if r.Dst == nil || family == 4 && r.Dst.IP.To4() == nil || family == 6 && r.Dst.IP.To4() != nil {
				t.Fatalf("family %d: %+v", family, r)
			}
		}
	}
	invalid := Route{Dst: parseCIDR("192.0.2.0/24"), Gw: net.ParseIP("2001:db8::1")}
	if Add(invalid) == nil || Delete(invalid) == nil {
		t.Fatal("accepted mixed families")
	}
}
