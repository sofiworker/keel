//go:build darwin || freebsd || netbsd || openbsd || dragonfly || solaris

package rawcap

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/net/bpf"
	"golang.org/x/sys/unix"
)

// bh_hdrlen may exclude trailing padding in the native BpfHdr structure.
const bpfMinHeader = int(unsafe.Offsetof(unix.BpfHdr{}.Hdrlen)) + 2

type bpfHandle struct {
	mu             sync.Mutex
	fd             int
	stats          Stats
	buf, pending   []byte
	timeout        time.Duration
	snapLen        int
	headerComplete bool
	linkType       uint32
}

func openBPF() (int, error) {
	// FreeBSD and OpenBSD provide a cloning device. macOS uses numbered nodes.
	for i := -1; i < 256; i++ {
		path := "/dev/bpf"
		if i >= 0 {
			path = fmt.Sprintf("/dev/bpf%d", i)
		}
		fd, err := unix.Open(path, unix.O_RDWR|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		if err == nil {
			return fd, nil
		}
		if errors.Is(err, os.ErrNotExist) && i >= 0 {
			break
		}
		if !errors.Is(err, unix.EBUSY) && !errors.Is(err, os.ErrNotExist) {
			return -1, fmt.Errorf("rawcap: open %s: %w", path, err)
		}
	}
	return -1, fmt.Errorf("rawcap: no free BPF device")
}

func openLive(name string, cfg Config) (Handle, error) {
	if len(name) == 0 || len(name) >= unix.IFNAMSIZ || strings.IndexByte(name, 0) >= 0 {
		return nil, fmt.Errorf("rawcap: invalid interface %q", name)
	}
	fd, err := openBPF()
	if err != nil {
		return nil, err
	}
	fail := func(op string, err error) (Handle, error) {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("rawcap: %s %s: %w", op, name, err)
	}
	// BIOCSBLEN must precede BIOCSETIF. Kernels may cap or reject the request,
	// so always size reads using the actual BIOCGBLEN result.
	_ = unix.IoctlSetPointerInt(fd, unix.BIOCSBLEN, cfg.BufferSize)
	var ifr [unix.BIOCSETIF >> 16 & 0x1fff]byte
	copy(ifr[:], name)
	if err := unix.IoctlSetString(fd, unix.BIOCSETIF, string(ifr[:])); err != nil {
		return fail("BIOCSETIF", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.BIOCIMMEDIATE, 1); err != nil {
		return fail("BIOCIMMEDIATE", err)
	}
	if cfg.Promiscuous {
		if err := unix.IoctlSetInt(fd, unix.BIOCPROMISC, 0); err != nil {
			return fail("BIOCPROMISC", err)
		}
	}
	size, err := unix.IoctlGetInt(fd, unix.BIOCGBLEN)
	if err != nil {
		return fail("BIOCGBLEN", err)
	}
	if size < bpfMinHeader {
		return fail("BIOCGBLEN", fmt.Errorf("invalid buffer length %d", size))
	}
	link, err := unix.IoctlGetInt(fd, unix.BIOCGDLT)
	if err != nil {
		return fail("BIOCGDLT", err)
	}
	return &bpfHandle{fd: fd, buf: make([]byte, size), timeout: cfg.Timeout, snapLen: cfg.SnapLen, linkType: uint32(link)}, nil
}

func (h *bpfHandle) LinkType() uint32 { return h.linkType }

// Limit each poll while holding mu so Close and writes can run on idle links.
func (h *bpfHandle) ReadPacket() (*Packet, error) {
	deadline := time.Now().Add(h.timeout)
	for {
		wait := 50 * time.Millisecond
		if h.timeout > 0 {
			wait = min(wait, time.Until(deadline))
			if wait <= 0 {
				return nil, ErrReadTimeout
			}
		}
		pkt, err := h.next(max(1, int(wait.Milliseconds())))
		if pkt != nil || err != nil {
			return pkt, err
		}
	}
}

func (h *bpfHandle) next(timeout int) (*Packet, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd < 0 {
		return nil, ErrHandleClosed
	}
	if len(h.pending) == 0 {
		fds := []unix.PollFd{{Fd: int32(h.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, timeout)
		if err == unix.EINTR {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("rawcap: poll: %w", err)
		}
		if n == 0 {
			return nil, nil
		}
		n, err = unix.Read(h.fd, h.buf)
		if err == unix.EINTR || err == unix.EAGAIN {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("rawcap: BPF read: %w", err)
		}
		if n == 0 {
			return nil, io.EOF
		}
		h.pending = h.buf[:n]
	}
	pkt, rest, err := parseBPFPacket(h.pending, h.snapLen)
	h.pending = rest
	if err == nil {
		h.stats.PacketsReceived++
	}
	return pkt, err
}

func parseBPFPacket(data []byte, snapLen int) (*Packet, []byte, error) {
	if len(data) < bpfMinHeader {
		return nil, nil, fmt.Errorf("rawcap: short BPF header: %d", len(data))
	}
	var hdr unix.BpfHdr
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&hdr)), bpfMinHeader), data)
	start, n := int(hdr.Hdrlen), int(hdr.Caplen)
	if start < bpfMinHeader || start > len(data) || n < 0 || n > len(data)-start || hdr.Caplen > hdr.Datalen {
		return nil, nil, fmt.Errorf("rawcap: malformed BPF packet")
	}
	end := start + n
	aligned := (end + unix.BPF_ALIGNMENT - 1) &^ (unix.BPF_ALIGNMENT - 1)
	packet := append([]byte(nil), data[start:start+min(n, snapLen)]...)
	ts := time.Unix(int64(hdr.Tstamp.Sec), int64(hdr.Tstamp.Usec)*1000)
	info := &PacketInfo{Timestamp: ts, CaptureLength: len(packet), Length: int(hdr.Datalen)}
	return &Packet{Data: packet, Info: info}, data[min(aligned, len(data)):], nil
}

func (h *bpfHandle) WritePacketData(pkt []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd < 0 {
		return ErrHandleClosed
	}
	if len(pkt) == 0 {
		return fmt.Errorf("rawcap: empty packet")
	}
	if !h.headerComplete {
		if err := unix.IoctlSetPointerInt(h.fd, unix.BIOCSHDRCMPLT, 1); err != nil {
			return fmt.Errorf("rawcap: BIOCSHDRCMPLT: %w", err)
		}
		h.headerComplete = true
	}
	n, err := unix.Write(h.fd, pkt)
	if err != nil {
		return fmt.Errorf("rawcap: BPF write: %w", err)
	}
	if n != len(pkt) {
		return io.ErrShortWrite
	}
	return nil
}

func (h *bpfHandle) SetBPF(raw []bpf.RawInstruction) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd < 0 {
		return ErrHandleClosed
	}
	if len(raw) == 0 {
		return fmt.Errorf("rawcap: empty filter")
	}
	insns := make([]unix.BpfInsn, len(raw))
	for i, op := range raw {
		insns[i] = unix.BpfInsn{Code: op.Op, Jt: op.Jt, Jf: op.Jf, K: op.K}
	}
	// Pass the native bpf_program through the platform libc ioctl. Both the
	// argument and its instruction array must stay pinned across the call.
	program := unix.BpfProgram{Len: uint32(len(insns)), Insns: &insns[0]}
	var pin runtime.Pinner
	pin.Pin(&program)
	pin.Pin(&insns[0])
	defer pin.Unpin()
	if err := unix.IoctlSetInt(h.fd, unix.BIOCSETF, int(uintptr(unsafe.Pointer(&program)))); err != nil {
		return fmt.Errorf("rawcap: BIOCSETF: %w", err)
	}
	h.pending = nil
	return nil
}

func (h *bpfHandle) RawHandle() (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd < 0 {
		return nil, ErrHandleClosed
	}
	return h.fd, nil
}

func (h *bpfHandle) Stats() *Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	stats := h.stats
	return &stats
}

func (h *bpfHandle) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fd < 0 {
		return nil
	}
	fd := h.fd
	h.fd = -1
	return unix.Close(fd)
}
