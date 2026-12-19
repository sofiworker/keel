package capture

import (
	"sync"
	"time"

	"github.com/sofiworker/keel/net/capture/pcap"
	"github.com/sofiworker/keel/net/capture/rawcap"
)

type captureWriter struct {
	writer *pcap.Writer
	mu     sync.Mutex
	closed bool
}

func (w *captureWriter) WritePacket(src source, packet *rawcap.Packet) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return rawcap.ErrHandleClosed
	}
	out := &pcap.Packet{InterfaceID: src.writerID, Data: packet.Data}
	if info := packet.Info; info != nil {
		out.Timestamp = info.Timestamp
		if info.Length >= len(packet.Data) {
			out.OriginalLen = uint32(info.Length)
		}
	}
	if out.Timestamp.IsZero() {
		out.Timestamp = time.Now().UTC()
	}
	return w.writer.WritePacket(out)
}

func (w *captureWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	return w.writer.Close()
}
