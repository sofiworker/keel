//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package route

import (
	"net"
	"testing"

	rib "golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

func TestRouteMessage(t *testing.T) {
	for _, r := range []Route{
		{Dst: parseCIDR("192.0.2.0/24"), Gw: net.ParseIP("192.0.2.1")},
		{Dst: parseCIDR("2001:db8::1/128"), Gw: net.ParseIP("2001:db8::2")},
		{Dst: parseCIDR("::/0"), Gw: net.ParseIP("2001:db8::2")},
	} {
		m, err := routeMessage(r, unix.RTM_ADD)
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		msgs, err := rib.ParseRIB(rib.RIBTypeRoute, b)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("decode: %v (%d messages)", err, len(msgs))
		}
		got, ok := fromMessage(msgs[0].(*rib.RouteMessage))
		if !ok || got.Dst.String() != r.Dst.String() || !got.Gw.Equal(r.Gw) {
			t.Fatalf("roundtrip %+v -> %+v", r, got)
		}
	}
	if _, ok := fromMessage(&rib.RouteMessage{}); ok {
		t.Fatal("empty message")
	}
}
