//go:build windows || darwin || freebsd || netbsd || openbsd || dragonfly

package netinfo

import (
	"net"
	"testing"
)

func TestLocalConnectionTables(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	packet, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	tcp, udp := uint16(ln.Addr().(*net.TCPAddr).Port), uint16(packet.LocalAddr().(*net.UDPAddr).Port)
	rows, err := Connections()
	if err != nil {
		t.Fatal(err)
	}
	var foundTCP, foundUDP bool
	for _, c := range rows {
		if !c.LocalIP.IsLoopback() {
			continue
		}
		if c.Proto == "tcp" && c.LocalPort == tcp && c.State == "LISTEN" {
			foundTCP = true
		}
		if c.Proto == "udp" && c.LocalPort == udp && c.State == "" {
			foundUDP = true
		}
	}
	if !foundTCP || !foundUDP {
		t.Fatalf("local TCP found=%v UDP found=%v (%d records)", foundTCP, foundUDP, len(rows))
	}
}

func TestNativeCounters(t *testing.T) {
	counters, err := IOCounters()
	if err != nil || len(counters) == 0 {
		t.Fatalf("IOCounters returned %d rows: %v", len(counters), err)
	}
	for _, row := range counters {
		if row.Name == "" {
			t.Fatal("missing interface name")
		}
	}
	m, err := ProtoCounters()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Ip.InReceives", "Tcp.ActiveOpens", "Udp.InDatagrams"} {
		if _, ok := m[key]; !ok {
			t.Errorf("missing counter %s", key)
		}
	}
}
