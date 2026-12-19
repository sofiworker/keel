//go:build windows

package netinfo

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestWindowsConnectionTables(t *testing.T) {
	for _, v6 := range []bool{false, true} {
		for _, proto := range []string{"tcp", "udp"} {
			b := make([]byte, 4+56)
			b[0] = 1
			row := b[4:]
			ip, port := net.ParseIP("192.0.2.1").To4(), 4
			if v6 {
				ip, port = net.ParseIP("2001:db8::1"), 20
			}
			if proto == "tcp" {
				if v6 {
					row[48] = 5
				} else {
					row[0] = 5
					row = row[4:]
				}
			}
			copy(row, ip)
			binary.BigEndian.PutUint16(row[port:], 5678)
			if proto == "tcp" {
				copy(row[port+4:], ip)
				binary.BigEndian.PutUint16(row[2*port+4:], 443)
			}
			rows, err := parseConnectionTable(b, proto, v6)
			if err != nil || len(rows) != 1 || !rows[0].LocalIP.Equal(ip) || rows[0].LocalPort != 5678 || rows[0].Proto != proto {
				t.Fatalf("rows=%v err=%v", rows, err)
			}
			if proto == "tcp" && (rows[0].State != "ESTABLISHED" || rows[0].RemotePort != 443 || !rows[0].RemoteIP.Equal(ip)) {
				t.Fatal(rows)
			}
			if _, err := parseConnectionTable(b[:7], proto, v6); err == nil {
				t.Fatal("accepted truncated row")
			}
		}
	}
}
