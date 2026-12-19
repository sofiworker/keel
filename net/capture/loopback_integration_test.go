//go:build integration && (windows || darwin || freebsd || netbsd || openbsd || dragonfly)

package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/sofiworker/keel/net/capture/pcap"
)

type loopbackOutput struct {
	bytes.Buffer
	stop    context.CancelFunc
	payload []byte
}

func (w *loopbackOutput) Write(b []byte) (int, error) {
	n, err := w.Buffer.Write(b)
	if bytes.HasSuffix(b, w.payload) {
		w.stop()
	}
	return n, err
}

// Verify the public capture path using only this test's local UDP endpoints.
func TestLoopbackCaptureExpression(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			loopback = iface.Name
			break
		}
	}
	if loopback == "" {
		t.Skip("loopback unavailable")
	}
	listen := func() *net.UDPConn {
		t.Helper()
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	src, match, other := listen(), listen(), listen()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output := &loopbackOutput{stop: cancel, payload: []byte("keel-loopback-match")}
	cfg := Config{Interfaces: []string{loopback}, Writer: output, Format: FormatPCAP}
	WithExpr(fmt.Sprintf("udp and src port %d and dst port %d", src.LocalAddr().(*net.UDPAddr).Port, match.LocalAddr().(*net.UDPAddr).Port))(&cfg)
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := src.WriteToUDP([]byte("keel-other"), other.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if _, err := src.WriteToUDP(output.payload, match.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	reader, err := pcap.NewReader(&output.Buffer)
	if err != nil {
		t.Fatal(err)
	}
	if reader.Header().Network != 0 {
		t.Errorf("expected DLT_NULL, got %d", reader.Header().Network)
	}
	packet, err := reader.ReadPacket()
	if err != nil || !bytes.HasSuffix(packet.Data, output.payload) {
		t.Fatalf("filtered packet missing or wrong: %v", err)
	}
	if _, err := reader.ReadPacket(); !errors.Is(err, io.EOF) {
		t.Fatalf("unexpected extra packet: %v", err)
	}
}
