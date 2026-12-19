package capture

import (
	"fmt"
	"math"

	"github.com/sofiworker/keel/net/capture/rawcap"
	"golang.org/x/net/bpf"
)

func attachFilterIfAny(handle rawcap.Handle, f Filter) error {
	raw, err := toRawInstructions(f)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > math.MaxUint16 {
		return fmt.Errorf("capture: BPF program too long (%d instructions)", len(raw))
	}
	return attachFilter(handle, raw)
}

func toRawInstructions(f Filter) ([]bpf.RawInstruction, error) {
	if len(f.Raw) > 0 {
		if len(f.Instructions) > 0 {
			return nil, fmt.Errorf("capture: conflicting raw and assembled filters")
		}
		return f.Raw, nil
	}
	if len(f.Instructions) == 0 {
		return nil, nil
	}
	return bpf.Assemble(f.Instructions)
}
