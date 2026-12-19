//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netinfo

import "testing"

func TestNetstatConnections(t *testing.T) {
	data := "Proto Recv-Q Send-Q Local Address Foreign Address (state)\n" +
		"tcp4 0 0 127.0.0.1.8080 *.* LISTEN\n" +
		"tcp6 0 0 fe80::1%en0.1234 2001:db8::1.443 FIN_WAIT_2\n" +
		"udp6 0 0 *.5353 *.*\n"
	got, err := parseNetstatConnections(data)
	if err != nil || len(got) != 3 || got[0].LocalPort != 8080 || got[1].State != "FIN_WAIT2" || got[1].RemotePort != 443 || !got[2].LocalIP.IsUnspecified() {
		t.Fatalf("rows=%v err=%v", got, err)
	}
	if _, err := parseNetstatConnections("tcp4 0 0 malformed *.* LISTEN"); err == nil {
		t.Fatal("malformed row")
	}
}

func TestNetstatCounters(t *testing.T) {
	got := parseNetstatCounters("ip:\n  14 total packets received\ntcp:\n  1 connection request\n  3 connection accepts\n  5 packets sent\nudp:\n  9 datagrams received\n  1 datagram output\n")
	for key, want := range map[string]uint64{"Ip.InReceives": 14, "Tcp.ActiveOpens": 1, "Tcp.PassiveOpens": 3, "Tcp.OutSegs": 5, "Udp.InDatagrams": 9, "Udp.OutDatagrams": 1} {
		if got[key] != want {
			t.Fatalf("%s: %v", key, got)
		}
	}
}
