package addr

import (
	"net"
	"testing"
)

func TestAddRequiresIPNet(t *testing.T) {
	if err := Add(Address{}); err == nil {
		t.Fatalf("expected error when IPNet missing")
	}
	if err := Delete(Address{}); err == nil {
		t.Fatalf("expected error when IPNet missing")
	}
}

func TestListInterface(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) == 0 {
		return
	}
	iface := ifaces[0]
	got, err := List(iface.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range got {
		if a.IfIndex != iface.Index || a.IPNet == nil || a.IPNet.IP == nil {
			t.Fatalf("invalid address: %+v", a)
		}
	}
}
