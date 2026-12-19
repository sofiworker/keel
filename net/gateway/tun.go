package gateway

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"sync"

	"github.com/sofiworker/keel/net/packet/layers"
)

// ErrTUNUnsupported means no native TUN driver is available on this platform.
var ErrTUNUnsupported = errors.New("gateway: TUN driver unavailable")

// TUN transports one complete IPv4 or IPv6 packet per Read or Write. Close
// must interrupt blocked I/O. Implementations hide any OS-specific headers.
type TUN interface {
	io.ReadWriteCloser
	Name() string
}

// OpenTUN opens a native TUN device. Configure interface addresses and host
// routes separately. Close the device or transfer ownership to Gateway.Run.
func OpenTUN(ctx context.Context, name string) (TUN, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	device, err := openTUN(name)
	if err != nil {
		return nil, fmt.Errorf("gateway: open TUN %q: %w", name, err)
	}
	if err := ctx.Err(); err != nil {
		_ = device.Close()
		return nil, err
	}
	return device, nil
}

// WithTUN adds an ingress device and the destination prefixes reachable
// through it. Register at least two devices. The most specific prefix wins.
// Run takes ownership and closes every device on startup failure or shutdown.
func WithTUN(device TUN, prefixes ...netip.Prefix) Option {
	routes := slices.Clone(prefixes)
	return func(g *Gateway) { g.ports = append(g.ports, &tunPort{device: device, prefixes: routes}) }
}

type tunPort struct {
	device   TUN
	prefixes []netip.Prefix
	writeMu  sync.Mutex
}

type ipRoute struct {
	prefix netip.Prefix
	port   *tunPort
}

func (g *Gateway) routes() ([]ipRoute, error) {
	if len(g.ports) == 0 {
		return nil, nil
	}
	if len(g.ports) < 2 {
		return nil, fmt.Errorf("gateway: routing requires two or more TUN devices")
	}
	names := make(map[string]bool)
	destinations := make(map[netip.Prefix]bool)
	var routes []ipRoute
	for _, port := range g.ports {
		if port.device == nil || port.device.Name() == "" {
			return nil, fmt.Errorf("gateway: a named TUN device is required")
		}
		name := port.device.Name()
		if names[name] {
			return nil, fmt.Errorf("gateway: duplicate TUN device %q", name)
		}
		names[name] = true
		for _, p := range port.prefixes {
			if !p.IsValid() || p.Addr().Is4In6() {
				return nil, fmt.Errorf("gateway: invalid prefix %v on %s", p, name)
			}
			p = p.Masked()
			if destinations[p] {
				return nil, fmt.Errorf("gateway: ambiguous route for %s", p)
			}
			destinations[p] = true
			routes = append(routes, ipRoute{prefix: p, port: port})
		}
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("gateway: at least one TUN destination required")
	}
	slices.SortFunc(routes, func(a, b ipRoute) int { return b.prefix.Bits() - a.prefix.Bits() })
	return routes, nil
}

const maxPacketSize = 40 + 65535 // IPv6 fixed header plus maximum ordinary payload

func (p *tunPort) forward(ctx context.Context, routes []ipRoute) error {
	buf := make([]byte, maxPacketSize)
	for ctx.Err() == nil {
		n, err := p.device.Read(buf)
		if n > 0 {
			pkt := buf[:n]
			if dst, ok := advancePacket(pkt); ok {
				for _, route := range routes {
					if !route.prefix.Contains(dst) {
						continue
					}
					if route.port != p {
						if err := route.port.send(pkt); err != nil {
							return err
						}
					}
					break
				}
			}
		}
		if err != nil {
			return fmt.Errorf("gateway: read %s: %w", p.device.Name(), err)
		}
		if n == 0 {
			return fmt.Errorf("gateway: read %s: %w", p.device.Name(), io.ErrNoProgress)
		}
	}
	return nil
}

func (p *tunPort) send(pkt []byte) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	n, err := p.device.Write(pkt)
	if err == nil && n != len(pkt) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return fmt.Errorf("gateway: write %s: %w", p.device.Name(), err)
	}
	return nil
}

// advancePacket validates datagram boundaries and drops malformed or expired
// packets. Recompute the IPv4 checksum over the complete header, including options.
func advancePacket(pkt []byte) (netip.Addr, bool) {
	if len(pkt) < 20 {
		return netip.Addr{}, false
	}
	switch pkt[0] >> 4 {
	case 4:
		hlen := int(pkt[0]&0xf) * 4
		if hlen < 20 || hlen > len(pkt) || int(binary.BigEndian.Uint16(pkt[2:])) != len(pkt) || pkt[8] <= 1 || layers.InternetChecksum(pkt[:hlen]) != 0 {
			return netip.Addr{}, false
		}
		pkt[8]--
		pkt[10], pkt[11] = 0, 0
		binary.BigEndian.PutUint16(pkt[10:], layers.InternetChecksum(pkt[:hlen]))
		return netip.AddrFrom4([4]byte(pkt[16:20])), true
	case 6:
		if len(pkt) < 40 || int(binary.BigEndian.Uint16(pkt[4:])) != len(pkt)-40 || pkt[7] <= 1 {
			return netip.Addr{}, false
		}
		pkt[7]--
		return netip.AddrFrom16([16]byte(pkt[24:40])), true
	}
	return netip.Addr{}, false
}
