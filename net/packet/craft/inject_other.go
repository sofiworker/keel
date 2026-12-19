//go:build !linux

package craft

import (
	"fmt"

	"github.com/sofiworker/keel/net/capture/rawcap"
)

// NewAFPacketInjector opens a native frame injector using /dev/bpf on BSD
// or Npcap on Windows. The returned injector implements io.Closer.
func NewAFPacketInjector(iface string) (Injector, error) {
	h, err := rawcap.OpenLive(iface, rawcap.Config{})
	if err != nil {
		return nil, fmt.Errorf("craft: open %q for injection: %w", iface, err)
	}
	return &nativeInjector{handle: h}, nil
}

type nativeInjector struct{ handle rawcap.Handle }

func (i *nativeInjector) Inject(frame []byte) error {
	if err := i.handle.WritePacketData(frame); err != nil {
		return fmt.Errorf("craft: inject frame: %w", err)
	}
	return nil
}

func (i *nativeInjector) Close() error { return i.handle.Close() }
