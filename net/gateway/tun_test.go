package gateway

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/sofiworker/keel/net/packet/layers"
)

type memoryTUN struct {
	name    string
	in, out chan []byte
	done    chan struct{}
	once    sync.Once
	short   bool
}

func testTUN(name string) *memoryTUN {
	return &memoryTUN{name: name, in: make(chan []byte, 8), out: make(chan []byte, 8), done: make(chan struct{})}
}
func (d *memoryTUN) Name() string { return d.name }
func (d *memoryTUN) Close() error { d.once.Do(func() { close(d.done) }); return nil }
func (d *memoryTUN) Read(buf []byte) (int, error) {
	select {
	case <-d.done:
		return 0, net.ErrClosed
	case packet := <-d.in:
		if packet == nil {
			return 0, io.EOF
		}
		return copy(buf, packet), nil
	}
}
func (d *memoryTUN) Write(packet []byte) (int, error) {
	if d.short {
		return len(packet) - 1, nil
	}
	select {
	case <-d.done:
		return 0, net.ErrClosed
	case d.out <- bytes.Clone(packet):
		return len(packet), nil
	}
}

func ipPacket(destination string, ttl byte) []byte {
	dst := netip.MustParseAddr(destination)
	if dst.Is4() {
		pkt := make([]byte, 28)
		pkt[0], pkt[3], pkt[8], pkt[9] = 0x46, byte(len(pkt)), ttl, 17
		copy(pkt[12:], []byte{192, 0, 2, 4})
		copy(pkt[16:], dst.AsSlice())
		copy(pkt[20:], []byte{1, 1, 1, 0})
		binary.BigEndian.PutUint16(pkt[10:], layers.InternetChecksum(pkt[:24]))
		return pkt
	}
	pkt := make([]byte, 44)
	pkt[0], pkt[5], pkt[6], pkt[7] = 0x60, 4, 17, ttl
	copy(pkt[24:], dst.AsSlice())
	return pkt
}

func TestTUNRouting(t *testing.T) {
	a, b, c := testTUN("left"), testTUN("right"), testTUN("default")
	g := New(nil,
		WithTUN(a, netip.MustParsePrefix("2001:db8::/32")),
		WithTUN(c, netip.MustParsePrefix("0.0.0.0/0")),
		WithTUN(b, netip.MustParsePrefix("198.51.100.0/24")),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- g.Run(ctx) }()
	a.in <- ipPacket("198.51.100.1", 1)
	a.in <- []byte{0x45}
	a.in <- ipPacket("2001:db8::1", 4) // no reflection
	a.in <- ipPacket("2001:db9::1", 4) // no matching route
	for _, tc := range []struct {
		from, to *memoryTUN
		dst      string
	}{
		{a, b, "198.51.100.2"}, {b, a, "2001:db8::1"}, {b, c, "203.0.113.1"},
	} {
		tc.from.in <- ipPacket(tc.dst, 3)
		select {
		case pkt := <-tc.to.out:
			if !bytes.Equal(pkt, ipPacket(tc.dst, 2)) {
				t.Fatalf("changed payload or bad TTL/checksum: %x", pkt)
			}
		case err := <-done:
			t.Fatalf("Run stopped: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := g.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Run(ctx); !errors.Is(err, ErrAlreadyRun) {
		t.Fatal(err)
	}
	for _, port := range []*memoryTUN{a, b, c} {
		if len(port.out) != 0 {
			t.Fatal("unexpected packet")
		}
		select {
		case <-port.done:
		default:
			t.Fatalf("%s left open", port.Name())
		}
	}
}

func TestTUNFailureClosesPeers(t *testing.T) {
	for _, want := range []error{io.ErrShortWrite, io.EOF, context.DeadlineExceeded} {
		a, b := testTUN("a"), testTUN("b")
		g := New(nil, WithTUN(a), WithTUN(b, netip.MustParsePrefix("::/0")))
		if want == io.ErrShortWrite {
			b.short = true
			a.in <- ipPacket("2001:db8::1", 5)
		}
		if want == io.EOF {
			a.in <- nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		err := g.Run(ctx)
		cancel()
		if !errors.Is(err, want) {
			t.Fatalf("Run: %v, want %v", err, want)
		}
		for _, d := range []*memoryTUN{a, b} {
			select {
			case <-d.done:
			default:
				t.Fatal("peer left open")
			}
		}
	}
}

func TestInvalidTUNRoutes(t *testing.T) {
	prefix := netip.MustParsePrefix("192.0.2.0/24")
	for _, opts := range [][]Option{
		{WithTUN(testTUN("a"))},
		{WithTUN(nil), WithTUN(testTUN("a"), prefix)},
		{WithTUN(testTUN("a")), WithTUN(testTUN("a"), prefix)},
		{WithTUN(testTUN("a")), WithTUN(testTUN("b"))},
		{WithTUN(testTUN("a"), prefix), WithTUN(testTUN("b"), netip.MustParsePrefix("192.0.2.5/24"))},
		{WithTUN(testTUN("a")), WithTUN(testTUN("b"), netip.Prefix{})},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := New(nil, opts...).Run(ctx)
		cancel()
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("invalid routes: %v", err)
		}
	}
}

func TestAdvancePacketRejectsInvalid(t *testing.T) {
	v4 := ipPacket("192.0.2.2", 42)
	v4[10] ^= 1
	v6 := ipPacket("2001:db8::2", 42)
	for _, bad := range [][]byte{nil, v4, v6[:28], v6[:43], make([]byte, 20), ipPacket("2001:db8::3", 1)} {
		if _, ok := advancePacket(bad); ok {
			t.Fatalf("accepted %x", bad)
		}
	}
}

func TestOpenTUNValidation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := OpenTUN(ctx, "bad"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := OpenTUN(context.Background(), "invalid/\x00name"); err == nil {
		t.Fatal("invalid name")
	}
}
