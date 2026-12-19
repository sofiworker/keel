//go:build !linux

package capture

import (
	"errors"
	"testing"

	"github.com/sofiworker/keel/net/capture/rawcap"
	"golang.org/x/net/bpf"
)

type filteringHandle struct {
	stubHandle
	raw []bpf.RawInstruction
	err error
}

func (h *filteringHandle) SetBPF(raw []bpf.RawInstruction) error { h.raw = raw; return h.err }

func TestNativeFilter(t *testing.T) {
	f := Filter{Instructions: []bpf.Instruction{bpf.RetConstant{Val: 32}}}
	if err := attachFilterIfAny(&stubHandle{}, Filter{}); err != nil {
		t.Fatal(err)
	}
	if err := attachFilterIfAny(&stubHandle{}, f); !errors.Is(err, rawcap.ErrFilterNotSupported) {
		t.Fatalf("unfiltered capture: %v", err)
	}
	h := &filteringHandle{}
	if err := attachFilterIfAny(h, f); err != nil || len(h.raw) != 1 || h.raw[0].K != 32 {
		t.Fatalf("filter=%v err=%v", h.raw, err)
	}
	h.err = errors.New("rejected")
	if err := attachFilterIfAny(h, Filter{Raw: h.raw}); !errors.Is(err, h.err) {
		t.Fatalf("lost filter error: %v", err)
	}
}
