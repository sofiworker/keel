//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package ethtool

import "testing"

func TestApplyMedia(t *testing.T) {
	info := &Info{Duplex: DuplexUnknown}
	applyMedia(info, 0x20, 3, 0x00100020)
	if !info.LinkDetected || !info.AutoNegotiation || info.Duplex != DuplexFull {
		t.Fatal(info)
	}
	applyMedia(info, 0x23, 1, 0x00200023)
	if info.LinkDetected || info.AutoNegotiation || info.Duplex != DuplexHalf {
		t.Fatal(info)
	}
}
