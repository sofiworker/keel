//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netutil

import (
	"encoding/binary"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestParseStats(t *testing.T) {
	msg := make([]byte, baudOffset+14*8)
	binary.NativeEndian.PutUint16(msg, uint16(len(msg)))
	msg[3] = interfaceMessage
	binary.NativeEndian.PutUint16(msg[unsafe.Offsetof(unix.IfMsghdr{}.Index):], 42)
	for i := 0; i < 14; i++ {
		binary.NativeEndian.PutUint64(msg[baudOffset+i*8:], uint64(1)<<35+uint64(i))
	}
	stats, err := parseStats(msg)
	if err != nil || stats[42].RxBytes != 1<<35+6 || stats[42].TxPackets != 1<<35+3 || stats[42].RxDropped != 1<<35+10 {
		t.Fatalf("stats=%v err=%v", stats, err)
	}
	for _, length := range []int{1, 3, len(msg) - 1} {
		if _, err := parseStats(msg[:length]); err == nil {
			t.Fatal("truncated stats")
		}
	}
}
