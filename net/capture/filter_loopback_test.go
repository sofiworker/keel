package capture

import (
	"encoding/binary"
	"testing"
)

func TestLoopbackFilter(t *testing.T) {
	corpus := buildPackets(t)
	for _, expr := range []string{"tcp", "udp dst port 53", "port 2048", "ip6 and port 22", "arp", "not arp", "host 192.168.1.1", "net 10.0.0.0/8", "src port 12345", "portrange 1-100", "tcp and not port 80"} {
		original, err := CompileExpr(expr, LinkTypeEN10MB)
		if err != nil {
			t.Fatal(err)
		}
		compiled := loopbackFilter(original)
		for name, pkt := range corpus {
			if name == "arp" {
				continue
			}
			family := loopbackFamily(uint32(binary.BigEndian.Uint16(pkt[12:])))
			record := make([]byte, 4)
			binary.BigEndian.PutUint32(record, family)
			record = append(record, pkt[14:]...)
			if got, want := runFilter(t, compiled, record), runFilter(t, original, pkt); got != want {
				t.Errorf("%s on %s = %v, want %v", expr, name, got, want)
			}
		}
	}
}
