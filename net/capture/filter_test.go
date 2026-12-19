package capture

import (
	"testing"

	"golang.org/x/net/bpf"
)

func TestFilterValidation(t *testing.T) {
	cfg := Config{Interfaces: []string{"not-an-interface"}}
	WithFilterRaw([]byte{1, 2, 3})(&cfg)
	if _, err := New(cfg); err == nil || err.Error() != "capture: truncated BPF instruction" {
		t.Fatalf("truncated raw filter: %v", err)
	}
	f := Filter{Instructions: []bpf.Instruction{bpf.RetConstant{Val: 128}}}
	raw, err := toRawInstructions(f)
	if err != nil || len(raw) != 1 || raw[0].K != 128 {
		t.Fatalf("filter=%v err=%v", raw, err)
	}
	f.Raw = raw
	if _, err := toRawInstructions(f); err == nil {
		t.Fatal("accepted conflicting filters")
	}
	if err := attachFilterIfAny(&stubHandle{}, Filter{Raw: make([]bpf.RawInstruction, 65536)}); err == nil {
		t.Fatal("accepted long filter")
	}
}
