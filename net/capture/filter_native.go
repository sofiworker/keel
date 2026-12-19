//go:build !linux

package capture

import (
	"github.com/sofiworker/keel/net/capture/rawcap"
	"golang.org/x/net/bpf"
)

func attachFilter(handle rawcap.Handle, raw []bpf.RawInstruction) error {
	setter, ok := handle.(interface {
		SetBPF([]bpf.RawInstruction) error
	})
	if !ok {
		return rawcap.ErrFilterNotSupported
	}
	return setter.SetBPF(raw)
}
