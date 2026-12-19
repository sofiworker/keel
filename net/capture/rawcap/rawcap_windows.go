//go:build windows

package rawcap

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/net/bpf"
	"golang.org/x/sys/windows"
)

const pcapErrorBufferSize = 256

// On Windows both timeval fields are 32 bits even on a 64-bit system.
type pcapPkthdr struct {
	Sec, Usec   int32
	Caplen, Len uint32
}

var (
	wpcapOnce                                          sync.Once
	wpcapErr                                           error
	procOpen, procNext, procClose, procSend            *windows.Proc
	procFilter, procNonblock, procGetErr, procDatalink *windows.Proc
)

func loadWpcap() error {
	wpcapOnce.Do(func() {
		dir, err := windows.GetSystemDirectory()
		if err != nil {
			wpcapErr = fmt.Errorf("rawcap: system directory: %w", err)
			return
		}
		// Resolve Packet.dll next to wpcap.dll even for Npcap installations
		// without WinPcap compatibility mode.
		var h windows.Handle
		for _, path := range []string{filepath.Join(dir, "Npcap", "wpcap.dll"), filepath.Join(dir, "wpcap.dll")} {
			h, err = windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
			if err == nil {
				break
			}
		}
		if err != nil {
			wpcapErr = fmt.Errorf("rawcap: load wpcap.dll (install Npcap): %w", err)
			return
		}
		dll := &windows.DLL{Name: "wpcap.dll", Handle: h}
		for name, target := range map[string]**windows.Proc{
			"pcap_open_live": &procOpen, "pcap_next_ex": &procNext, "pcap_close": &procClose,
			"pcap_sendpacket": &procSend, "pcap_setfilter": &procFilter,
			"pcap_setnonblock": &procNonblock, "pcap_geterr": &procGetErr,
			"pcap_datalink": &procDatalink,
		} {
			*target, err = dll.FindProc(name)
			if err != nil {
				wpcapErr = fmt.Errorf("rawcap: resolve %s: %w", name, err)
				_ = dll.Release()
				return
			}
		}
	})
	return wpcapErr
}

type wpcapHandle struct {
	mu             sync.Mutex
	pcap           uintptr
	stats          Stats
	done           chan struct{}
	timeout        time.Duration
	index, snapLen int
	linkType       uint32
}

// Accept the same interface names as net.Interfaces and native Npcap names.
func pcapDevice(name string) (string, int) {
	const prefix = `\Device\NPF_`
	if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
		return prefix + name, 0
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return name, 0
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return prefix + "Loopback", iface.Index
	}
	row, err := netutil.InterfaceRow(uint32(iface.Index))
	if err != nil {
		return name, iface.Index
	}
	return prefix + row.InterfaceGuid.String(), iface.Index
}

func openLive(interfaceName string, cfg Config) (Handle, error) {
	if err := loadWpcap(); err != nil {
		return nil, err
	}
	if cfg.SnapLen > math.MaxInt32 {
		return nil, fmt.Errorf("rawcap: invalid snaplen %d", cfg.SnapLen)
	}
	device, index := pcapDevice(interfaceName)
	name, err := windows.BytePtrFromString(device)
	if err != nil {
		return nil, fmt.Errorf("rawcap: interface name: %w", err)
	}
	var promisc uintptr
	if cfg.Promiscuous {
		promisc = 1
	}
	var errbuf [pcapErrorBufferSize]byte
	timeout := max(1, min(cfg.Timeout.Milliseconds(), math.MaxInt32))
	pcap, _, _ := procOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(cfg.SnapLen), promisc, uintptr(timeout), uintptr(unsafe.Pointer(&errbuf[0])))
	if pcap == 0 {
		message, _, _ := bytes.Cut(errbuf[:], []byte{0})
		return nil, fmt.Errorf("rawcap: pcap_open_live(%s) failed: %s", interfaceName, message)
	}
	// A blocking pcap_next_ex may outlive a read timeout on an idle adapter.
	// Nonblocking reads allow Close to serialize all access to pcap_t.
	if code, _, _ := procNonblock.Call(pcap, 1, uintptr(unsafe.Pointer(&errbuf[0]))); int32(code) < 0 {
		_, _, _ = procClose.Call(pcap)
		return nil, fmt.Errorf("rawcap: pcap_setnonblock: %s", windows.ByteSliceToString(errbuf[:]))
	}
	link, _, _ := procDatalink.Call(pcap)
	if int32(link) < 0 {
		_, _, _ = procClose.Call(pcap)
		return nil, fmt.Errorf("rawcap: pcap_datalink failed on %s", interfaceName)
	}
	return &wpcapHandle{pcap: pcap, done: make(chan struct{}), timeout: cfg.Timeout, index: index, snapLen: cfg.SnapLen, linkType: uint32(link)}, nil
}

func (h *wpcapHandle) LinkType() uint32 { return h.linkType }

func (h *wpcapHandle) ReadPacket() (*Packet, error) {
	deadline := time.Now().Add(h.timeout)
	for {
		pkt, err := h.next()
		if err != nil || pkt != nil {
			return pkt, err
		}
		wait := time.Millisecond
		if h.timeout > 0 {
			wait = min(wait, time.Until(deadline))
			if wait <= 0 {
				return nil, ErrReadTimeout
			}
		}
		select {
		case <-h.done:
			return nil, ErrHandleClosed
		case <-time.After(wait):
		}
	}
}

func (h *wpcapHandle) next() (*Packet, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pcap == 0 {
		return nil, ErrHandleClosed
	}
	var hdr *pcapPkthdr
	var data *byte
	code, _, _ := procNext.Call(h.pcap, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data)))
	switch int32(code) {
	case 1:
		if hdr == nil || hdr.Caplen > uint32(h.snapLen) || hdr.Caplen > hdr.Len || data == nil && hdr.Caplen != 0 {
			return nil, fmt.Errorf("rawcap: malformed Npcap packet")
		}
		packet := bytes.Clone(unsafe.Slice(data, hdr.Caplen))
		h.stats.PacketsReceived++
		info := &PacketInfo{
			Timestamp:      time.Unix(int64(hdr.Sec), int64(hdr.Usec)*1000),
			CaptureLength:  len(packet),
			Length:         int(hdr.Len),
			InterfaceIndex: h.index,
		}
		return &Packet{Data: packet, Info: info}, nil
	case 0:
		return nil, nil
	case -2:
		return nil, io.EOF
	default:
		return nil, h.failure("pcap_next_ex", int32(code))
	}
}

// failure copies the diagnostic while the handle still owns the C string.
func (h *wpcapHandle) failure(op string, code int32) error {
	p, _, _ := procGetErr.Call(h.pcap)
	message := windows.BytePtrToString(*(**byte)(unsafe.Pointer(&p)))
	return fmt.Errorf("rawcap: %s (%d): %s", op, code, message)
}

func (h *wpcapHandle) WritePacketData(packet []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pcap == 0 {
		return ErrHandleClosed
	}
	if len(packet) == 0 || len(packet) > math.MaxInt32 {
		return fmt.Errorf("rawcap: invalid packet length %d", len(packet))
	}
	code, _, _ := procSend.Call(h.pcap, uintptr(unsafe.Pointer(&packet[0])), uintptr(len(packet)))
	if int32(code) != 0 {
		return h.failure("pcap_sendpacket", int32(code))
	}
	return nil
}

func (h *wpcapHandle) SetBPF(insns []bpf.RawInstruction) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pcap == 0 {
		return ErrHandleClosed
	}
	if len(insns) == 0 {
		return fmt.Errorf("rawcap: empty filter")
	}
	program := struct {
		Length       uint32
		Instructions *bpf.RawInstruction
	}{uint32(len(insns)), &insns[0]}
	code, _, _ := procFilter.Call(h.pcap, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(insns)
	if int32(code) != 0 {
		return h.failure("pcap_setfilter", int32(code))
	}
	return nil
}

func (h *wpcapHandle) RawHandle() (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pcap == 0 {
		return nil, ErrHandleClosed
	}
	return h.pcap, nil
}

func (h *wpcapHandle) Stats() *Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	snapshot := h.stats
	return &snapshot
}

func (h *wpcapHandle) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pcap != 0 {
		close(h.done)
		_, _, _ = procClose.Call(h.pcap)
		h.pcap = 0
	}
	return nil
}
