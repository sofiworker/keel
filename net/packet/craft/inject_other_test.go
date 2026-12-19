//go:build !linux

package craft

import (
	"bytes"
	"errors"
	"testing"

	"github.com/sofiworker/keel/net/capture/rawcap"
)

type testHandle struct {
	rawcap.Handle
	frame  []byte
	closed bool
}

func (h *testHandle) WritePacketData(p []byte) error {
	if h.closed {
		return rawcap.ErrHandleClosed
	}
	h.frame = bytes.Clone(p)
	return nil
}
func (h *testHandle) Close() error { h.closed = true; return nil }

func TestNativeInjector(t *testing.T) {
	h := &testHandle{}
	inj := &nativeInjector{handle: h}
	frame := buildTCPFrame(t, "payload")
	if err := inj.Inject(frame); err != nil || !bytes.Equal(frame, h.frame) {
		t.Fatalf("frame: %v", err)
	}
	if err := inj.Close(); err != nil || !h.closed {
		t.Fatal(err)
	}
	if err := inj.Inject(frame); !errors.Is(err, rawcap.ErrHandleClosed) {
		t.Fatal(err)
	}
}
