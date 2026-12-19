package capture

import (
	"encoding/binary"
	"runtime"

	"golang.org/x/net/bpf"
)

// loopbackFilter adapts the Ethernet templates emitted by CompileExpr to
// DLT_NULL. Each Ethernet type load begins a chain of type comparisons via
// its false branches. Port numbers and IPv4 literals may equal an EtherType,
// so rewriting arbitrary JumpIf constants would change the filter semantics.
func loopbackFilter(program []bpf.Instruction) []bpf.Instruction {
	const delta = 14 - 4
	out := append([]bpf.Instruction(nil), program...)
	for i, op := range program {
		switch ins := op.(type) {
		case bpf.LoadAbsolute:
			if ins.Off == 12 {
				out[i] = bpf.LoadAbsolute{Size: 4, Off: 0}
				for j := i + 1; j < len(program); {
					jump, ok := program[j].(bpf.JumpIf)
					if !ok || jump.Cond != bpf.JumpEqual || jump.SkipTrue == jump.SkipFalse {
						break
					}
					jump.Val = loopbackFamily(jump.Val)
					out[j] = jump
					j += int(jump.SkipFalse) + 1
				}
				continue
			}
			ins.Off -= delta
			out[i] = ins
		case bpf.LoadIndirect:
			ins.Off -= delta
			out[i] = ins
		case bpf.LoadMemShift:
			ins.Off -= delta
			out[i] = ins
		}
	}
	return out
}

func loopbackFamily(etherType uint32) uint32 {
	// DLT_NULL stores the host-order address family. Npcap uses the same
	// IPv6 code as OpenBSD. BPF word loads interpret bytes in network order.
	var family uint32
	switch etherType {
	case 0x0800:
		family = 2
	case 0x86dd:
		switch runtime.GOOS {
		case "darwin", "ios":
			family = 30
		case "freebsd", "dragonfly":
			family = 28
		default:
			family = 24
		}
	default:
		return 0xffffffff // ARP and RARP have no DLT_NULL family
	}
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], family)
	return binary.BigEndian.Uint32(b[:])
}
