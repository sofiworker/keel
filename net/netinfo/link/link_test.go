package link

import (
	"net"
	"testing"

	"github.com/sofiworker/keel/net/netinfo/ethtool"
)

func TestHasCarrier(t *testing.T) {
	l := Link{}
	if HasCarrier(l) {
		t.Fatalf("expected no carrier for zero link")
	}

	l.LinkDetected = true
	if !HasCarrier(l) {
		t.Fatalf("expected carrier from LinkDetected flag")
	}

	l.Ethtool = &ethtool.Info{LinkDetected: false}
	if HasCarrier(l) {
		t.Fatalf("expected ethtool value to take precedence")
	}
}

func TestIsUp(t *testing.T) {
	l := Link{Up: true}
	if !IsUp(l) {
		t.Fatalf("expected IsUp true")
	}
	l.Up = false
	if IsUp(l) {
		t.Fatalf("expected IsUp false")
	}
}

func TestListLinks(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil || len(ifaces) == 0 {
		return
	}
	links, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(links) == 0 {
		t.Fatal("empty link list")
	}
	for _, l := range links {
		if l.Name == "" || l.Index <= 0 || l.Duplex == "" {
			t.Fatalf("invalid link: %+v", l)
		}
		if info := l.Ethtool; info != nil && (info.Duplex != l.Duplex || info.Driver != l.Driver ||
			info.FirmwareVersion != l.FirmwareVersion || info.DriverVersion != l.DriverVersion ||
			info.BusInfo != l.BusInfo || info.AutoNegotiation != l.AutoNegotiation) {
			t.Fatalf("inconsistent ethtool metadata: %+v", l)
		}
	}
}
