package netutil

import (
	"net"
	"testing"
)

func TestPrefix(t *testing.T) {
	for _, cidr := range []string{"192.0.2.3/24", "2001:db8::23/64", "0.0.0.0/0"} {
		ip, n, _ := net.ParseCIDR(cidr)
		n.IP = ip
		got, ones, err := Prefix(n)
		if want, bits := n.Mask.Size(); err != nil || !ip.Equal(got) || len(got)*8 != bits || ones != want {
			t.Fatalf("%s: %v %d %v", cidr, got, ones, err)
		}
	}
	for _, n := range []*net.IPNet{nil, {}, {IP: net.IPv4zero, Mask: net.CIDRMask(128, 128)}, {IP: net.IPv4zero, Mask: net.IPMask{1, 1, 1, 1}}} {
		if _, _, err := Prefix(n); err == nil {
			t.Fatalf("accepted %v", n)
		}
	}
}

func TestInterface(t *testing.T) {
	if _, err := Interface(0, ""); err == nil {
		t.Fatal("accepted missing interface")
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(ifaces) == 0 {
		return
	}
	first := ifaces[0]
	if i, err := Interface(first.Index, ""); err != nil || i.Name != first.Name {
		t.Fatalf("by index: %v %v", i, err)
	}
	if i, err := Interface(0, first.Name); err != nil || i.Index != first.Index {
		t.Fatalf("by name: %v %v", i, err)
	}
	if _, err := Interface(first.Index+1, first.Name); err == nil {
		t.Fatal("accepted mismatched identifiers")
	}
}
