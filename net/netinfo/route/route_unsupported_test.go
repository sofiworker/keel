//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package route

import "testing"

func TestUnsupportedStubRoute(t *testing.T) {
	r := Route{Dst: parseCIDR("192.0.2.0/24")}
	if Add(r) != ErrNotSupported || Delete(r) != ErrNotSupported {
		t.Fatal("expected unsupported mutations")
	}
	if _, err := List(0); err != ErrNotSupported {
		t.Fatal(err)
	}
}
