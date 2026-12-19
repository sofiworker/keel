//go:build windows

package netutil

import (
	"net"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestSockaddr(t *testing.T) {
	for _, name := range []string{"192.0.2.1", "2001:db8::1", "fe80::a"} {
		ip := net.ParseIP(name)
		sa := Sockaddr(ip, 7)
		if got := IP(sa); !ip.Equal(got) {
			t.Fatalf("%s became %v", name, got)
		}
		if ip.IsLinkLocalUnicast() && (*windows.RawSockaddrInet6)(unsafe.Pointer(&sa)).Scope_id != 7 {
			t.Fatal("missing zone")
		}
	}
	if IP(Sockaddr(nil, 0)) != nil {
		t.Fatal("invalid address")
	}
	if err := ChangeRow("KeelMissingProcedure", nil); err == nil {
		t.Fatal("missing procedure")
	}
}

// The table begins at offset eight on both Windows ABIs. Match its records
// against per-index queries to catch a shifted first row or wrong stride.
func TestInterfaceRows(t *testing.T) {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		t.Fatal(err)
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	rows := InterfaceRows(table)
	if len(rows) == 0 {
		t.Fatal("no interface records")
	}
	for _, row := range rows {
		if row.InterfaceIndex == 0 {
			t.Fatal("missing index")
		}
		got, err := InterfaceRow(row.InterfaceIndex)
		if err != nil {
			t.Fatal(err)
		}
		if got.InterfaceGuid != row.InterfaceGuid || got.Alias != row.Alias {
			t.Fatalf("row mismatch at index %d", row.InterfaceIndex)
		}
	}
}
