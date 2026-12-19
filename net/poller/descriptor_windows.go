//go:build windows

package poller

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winsock     = windows.NewLazySystemDLL("ws2_32.dll")
	wsaPoll     = winsock.NewProc("WSAPoll")
	ioctlsocket = winsock.NewProc("ioctlsocket")
)

// WSAPOLLFD uses a pointer-sized SOCKET, including on 64-bit Windows.
type pollHandle = windows.Handle
type pollFD struct {
	Fd              pollHandle
	Events, Revents int16
}

const (
	pollIn    = 0x0300 // POLLRDNORM | POLLRDBAND
	pollOut   = 0x0010
	pollHup   = 0x0002
	pollError = 0x0001 | 0x0004 // POLLERR | POLLNVAL
)

func waitDescriptors(fds []pollFD, timeout int) (int, error) {
	for {
		n, _, err := wsaPoll.Call(uintptr(unsafe.Pointer(&fds[0])), uintptr(len(fds)), uintptr(timeout))
		if int32(n) >= 0 {
			return int(n), nil
		}
		if err != windows.WSAEINTR {
			return 0, err
		}
	}
}

func setNonblock(fd int) error {
	const fionbio = 0x8004667e
	on := uint32(1)
	r, _, err := ioctlsocket.Call(uintptr(fd), fionbio, uintptr(unsafe.Pointer(&on)))
	if int32(r) != 0 {
		return err
	}
	return nil
}

// A connected loopback datagram socket can wake itself. It accepts packets
// only from its own bound address and port.
func newWakePair() (int, int, error) {
	var data windows.WSAData
	if err := windows.WSAStartup(0x202, &data); err != nil {
		return 0, 0, err
	}
	s, err := windows.WSASocket(windows.AF_INET, windows.SOCK_DGRAM, windows.IPPROTO_UDP, nil, 0, windows.WSA_FLAG_NO_HANDLE_INHERIT|windows.WSA_FLAG_OVERLAPPED)
	if err != nil {
		_ = windows.WSACleanup()
		return 0, 0, err
	}
	if err = windows.Bind(s, &windows.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err == nil {
		var addr windows.Sockaddr
		if addr, err = windows.Getsockname(s); err == nil {
			err = windows.Connect(s, addr)
		}
	}
	if err == nil {
		err = setNonblock(int(s))
	}
	if err != nil {
		closeWakePair(int(s), int(s))
		return 0, 0, err
	}
	return int(s), int(s), nil
}

func closeWakePair(r, _ int) {
	_ = windows.Closesocket(windows.Handle(r))
	_ = windows.WSACleanup()
}

func wouldBlock(err error) bool { return err == windows.WSAEWOULDBLOCK }

func descriptorIO(fd int, b []byte, write bool) (int, error) {
	buf := windows.WSABuf{Len: uint32(len(b)), Buf: unsafe.SliceData(b)}
	var n, flags uint32
	var err error
	if write {
		err = windows.WSASend(windows.Handle(fd), &buf, 1, &n, 0, nil, nil)
	} else {
		err = windows.WSARecv(windows.Handle(fd), &buf, 1, &n, &flags, nil, nil)
	}
	return int(n), err
}
