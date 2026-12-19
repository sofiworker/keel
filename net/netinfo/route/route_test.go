package route

import (
	"net"
	"testing"
)

func TestAddDeleteRequireTarget(t *testing.T) {
	if err := Add(Route{}); err == nil {
		t.Fatalf("expected error when dst/gw missing")
	}
	if err := Delete(Route{}); err == nil {
		t.Fatalf("expected error when dst/gw missing")
	}
}

func parseCIDR(c string) *net.IPNet {
	_, n, _ := net.ParseCIDR(c)
	return n
}
