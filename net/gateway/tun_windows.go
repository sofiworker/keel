//go:build windows

package gateway

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Wintun's native ring is owned by the session. Read and Write copy while
// holding a shared lock. Close signals the stop event before taking the
// exclusive lock so it can safely release the session on an idle adapter.
type winTUN struct {
	name             string
	api              *wintunAPI
	adapter, session uintptr
	ready, stop      windows.Handle
	mu               sync.RWMutex
	closeOnce        sync.Once
	closeErr         error
}

type wintunAPI struct {
	open, create, closeAdapter       uintptr
	start, end, readEvent            uintptr
	receive, release, allocate, send uintptr
}

var loadWintun = sync.OnceValues(func() (*wintunAPI, error) {
	library, err := windows.LoadLibraryEx("wintun.dll", 0, windows.LOAD_LIBRARY_SEARCH_APPLICATION_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, fmt.Errorf("load wintun.dll: %w: %w", ErrTUNUnsupported, err)
	}
	var api wintunAPI
	for name, addr := range map[string]*uintptr{
		"WintunOpenAdapter": &api.open, "WintunCreateAdapter": &api.create, "WintunCloseAdapter": &api.closeAdapter,
		"WintunStartSession": &api.start, "WintunEndSession": &api.end, "WintunGetReadWaitEvent": &api.readEvent,
		"WintunReceivePacket": &api.receive, "WintunReleaseReceivePacket": &api.release,
		"WintunAllocateSendPacket": &api.allocate, "WintunSendPacket": &api.send,
	} {
		*addr, err = windows.GetProcAddress(library, name)
		if err != nil {
			_ = windows.FreeLibrary(library)
			return nil, fmt.Errorf("resolve %s: %w: %w", name, ErrTUNUnsupported, err)
		}
	}
	return &api, nil
})

func openTUN(name string) (TUN, error) {
	if name == "" {
		return nil, fmt.Errorf("gateway: Wintun adapter name is required")
	}
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	api, err := loadWintun()
	if err != nil {
		return nil, err
	}
	adapter, _, errno := syscall.SyscallN(api.open, uintptr(unsafe.Pointer(ptr)))
	if adapter == 0 && (errno == windows.ERROR_FILE_NOT_FOUND || errno == windows.ERROR_NOT_FOUND) {
		kind, _ := windows.UTF16PtrFromString("Keel")
		adapter, _, errno = syscall.SyscallN(api.create, uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(kind)), 0)
	}
	if adapter == 0 {
		return nil, fmt.Errorf("gateway: Wintun adapter: %w", errno)
	}
	return api.newSession(name, adapter)
}

func (api *wintunAPI) newSession(name string, adapter uintptr) (TUN, error) {
	const capacity = 4 << 20
	session, _, errno := syscall.SyscallN(api.start, adapter, capacity)
	if session == 0 {
		_, _, _ = syscall.SyscallN(api.closeAdapter, adapter)
		return nil, fmt.Errorf("gateway: WintunStartSession: %w", errno)
	}
	ready, _, errno := syscall.SyscallN(api.readEvent, session)
	var stop windows.Handle
	var err error
	if ready == 0 {
		err = errno
	} else {
		stop, err = windows.CreateEvent(nil, 1, 0, nil)
	}
	if err != nil {
		_, _, _ = syscall.SyscallN(api.end, session)
		_, _, _ = syscall.SyscallN(api.closeAdapter, adapter)
		return nil, fmt.Errorf("gateway: Wintun session event: %w", err)
	}
	return &winTUN{name: name, api: api, adapter: adapter, session: session, ready: windows.Handle(ready), stop: stop}, nil
}

func (d *winTUN) Name() string { return d.name }

func (d *winTUN) Read(buf []byte) (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.session == 0 {
		return 0, net.ErrClosed
	}
	for {
		var size uint32
		ptr, _, errno := syscall.SyscallN(d.api.receive, d.session, uintptr(unsafe.Pointer(&size)))
		if ptr != 0 {
			// WintunReleaseReceivePacket has a void return type.
			defer func() { _, _, _ = syscall.SyscallN(d.api.release, d.session, ptr) }()
			if int(size) > len(buf) || size > 65535 {
				return 0, io.ErrShortBuffer
			}
			data := unsafe.Slice(*(**byte)(unsafe.Pointer(&ptr)), size)
			return copy(buf, data), nil
		}
		if errno != windows.ERROR_NO_MORE_ITEMS {
			return 0, fmt.Errorf("gateway: WintunReceivePacket: %w", errno)
		}
		event, err := windows.WaitForMultipleObjects([]windows.Handle{d.stop, d.ready}, false, windows.INFINITE)
		if err != nil {
			return 0, fmt.Errorf("gateway: Wintun wait: %w", err)
		}
		if event == windows.WAIT_OBJECT_0 {
			return 0, net.ErrClosed
		}
	}
}

func (d *winTUN) Write(pkt []byte) (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.session == 0 {
		return 0, net.ErrClosed
	}
	if len(pkt) == 0 || len(pkt) > 65535 {
		return 0, fmt.Errorf("gateway: Wintun: invalid packet length %d", len(pkt))
	}
	ptr, _, errno := syscall.SyscallN(d.api.allocate, d.session, uintptr(len(pkt)))
	if ptr == 0 {
		return 0, fmt.Errorf("gateway: WintunAllocateSendPacket: %w", errno)
	}
	copy(unsafe.Slice(*(**byte)(unsafe.Pointer(&ptr)), len(pkt)), pkt)
	_, _, _ = syscall.SyscallN(d.api.send, d.session, ptr)
	return len(pkt), nil
}

func (d *winTUN) Close() error {
	d.closeOnce.Do(func() {
		err := windows.SetEvent(d.stop)
		d.mu.Lock()
		defer d.mu.Unlock()
		_, _, _ = syscall.SyscallN(d.api.end, d.session)
		_, _, _ = syscall.SyscallN(d.api.closeAdapter, d.adapter)
		d.session = 0
		d.closeErr = errors.Join(err, windows.CloseHandle(d.stop))
	})
	return d.closeErr
}
