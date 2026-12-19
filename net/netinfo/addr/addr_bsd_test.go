//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package addr

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAliasRequest(t *testing.T) {
	ip := net.ParseIP("192.0.2.1").To4()
	peer := net.ParseIP("192.0.2.2").To4()
	mask := net.CIDRMask(24, 32)
	b := aliasRequest("en0", ip, peer, mask, unix.SIOCAIFADDR)
	if string(b[:3]) != "en0" || b[16] != 16 || b[17] != unix.AF_INET ||
		!ip.Equal(b[20:24]) || !peer.Equal(b[36:40]) || net.IPMask(b[52:56]).String() != mask.String() {
		t.Fatalf("alias: %x", b)
	}
	a := Address{IPNet: &net.IPNet{IP: ip, Mask: mask}}
	if Add(a) == nil || Delete(a) == nil {
		t.Fatal("accepted missing interface")
	}
}
