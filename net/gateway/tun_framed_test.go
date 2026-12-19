//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package gateway

import (
	"bytes"
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFramedTUN(t *testing.T) {
	raw := testTUN("tun0")
	d := &framedTUN{TUN: raw}
	for addr, family := range map[string]uint32{"192.0.2.1": unix.AF_INET, "2001:db8::1": unix.AF_INET6} {
		p := ipPacket(addr, 64)
		if n, err := d.Write(p); n != len(p) || err != nil {
			t.Fatalf("write %d %v", n, err)
		}
		frame := <-raw.out
		if binary.BigEndian.Uint32(frame) != family {
			t.Fatalf("bad family %x", frame[:4])
		}
		raw.in <- frame
		got := make([]byte, len(p))
		if n, err := d.Read(got); err != nil || n != len(p) || !bytes.Equal(got, p) {
			t.Fatalf("read %d %v", n, err)
		}
	}
	raw.in <- []byte{0, 0, 0, 0, 0x45}
	if _, err := d.Read(make([]byte, 64)); err == nil {
		t.Fatal("bad family")
	}
}
