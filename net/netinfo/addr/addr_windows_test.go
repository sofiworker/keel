//go:build windows

package addr

import (
	"errors"
	"net"
	"testing"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
)

func TestWindowsAddressRow(t *testing.T) {
	if unsafe.Sizeof(unicastRow{}) != 80 || unsafe.Offsetof(unicastRow{}.InterfaceLuid) != 32 {
		t.Fatal("incorrect MIB_UNICASTIPADDRESS_ROW layout")
	}
	adapters := []adapterInfo{{Name: "{abc}", FriendlyName: "Ethernet", IfIndex: 5, IPv6Index: 6}}
	for _, tc := range []struct {
		name, cidr string
		index      int
	}{{"{ABC}", "192.0.2.3/24", 5}, {"Ethernet", "fe80::a/64", 6}, {"", "::1/128", 6}} {
		ip, n, _ := net.ParseCIDR(tc.cidr)
		n.IP = ip
		a := Address{IfName: tc.name, IPNet: n}
		if tc.name == "" {
			a.IfIndex = tc.index
		}
		row, err := addressRow(a, adapters)
		got := netutil.IP(*(*windows.RawSockaddrInet)(unsafe.Pointer(&row.Address)))
		if prefix, _ := n.Mask.Size(); err != nil || int(row.InterfaceIndex) != tc.index ||
			!ip.Equal(got) || int(row.OnLinkPrefixLength) != prefix || row.ValidLifetime == 0 {
			t.Fatalf("%s: %+v %v", tc.cidr, row, err)
		}
	}
	a := Address{IfIndex: 5, IfName: "missing", IPNet: &net.IPNet{IP: net.IPv4zero, Mask: net.CIDRMask(32, 32)}}
	if _, err := addressRow(a, adapters); err == nil {
		t.Fatal("accepted wrong name")
	}
	a.Peer = a.IPNet
	if _, err := addressRow(a, adapters); !errors.Is(err, ErrNotSupported) {
		t.Fatal(err)
	}
	for _, change := range []func(Address) error{Add, Delete} {
		if err := change(Address{IPNet: a.IPNet}); err == nil {
			t.Fatal("accepted missing interface")
		}
	}
}

func TestWindowsScope(t *testing.T) {
	for ip, want := range map[string]int{"::1": 1, "127.0.0.1": 1, "169.254.0.1": 2, "fe80::a": 2, "ff05::1": 5, "192.0.2.1": 0, "2001:db8::1": 0} {
		if got := scopeOf(net.ParseIP(ip)); got != want {
			t.Errorf("scopeOf(%s)=%d want %d", ip, got, want)
		}
	}
}

// Verify that a row rebuilt from List identifies the same kernel entry via
// the read-only IP Helper query, including its interface index and prefix.
func TestAddressRowLookup(t *testing.T) {
	adapters, err := fetchAdapters()
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := List("")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, a := range addresses {
		if !a.IPNet.IP.IsLoopback() {
			continue
		}
		row, err := addressRow(a, adapters)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.GetUnicastIpAddressEntry((*windows.MibUnicastIpAddressRow)(unsafe.Pointer(&row))); err != nil {
			t.Fatalf("loopback address query: %v", err)
		}
		if ones, _ := a.IPNet.Mask.Size(); int(row.OnLinkPrefixLength) != ones {
			t.Errorf("prefix=%d, want %d", row.OnLinkPrefixLength, ones)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no loopback addresses")
	}
}
