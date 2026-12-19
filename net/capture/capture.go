// Package capture 提供实时抓包、BPF 过滤和 pcap、pcapng 文件写入。
// Package capture filters live packets with BPF and records them in pcap or pcapng files.
package capture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/sofiworker/keel/net/capture/pcap"
	"github.com/sofiworker/keel/net/capture/rawcap"
	"golang.org/x/net/bpf"
)

type Format = pcap.Format

const (
	FormatPCAP   = pcap.FormatPCAP
	FormatPCAPNG = pcap.FormatPCAPNG
)

// Config 捕获配置。
type Config struct {
	Interfaces  []string      // 要捕获的网卡列表，pcap 格式仅支持单网卡。
	SnapLen     int           // 截获长度
	BufferSize  int           // 套接字缓冲区
	Promiscuous bool          // 混杂模式
	Timeout     time.Duration // 读取超时
	Format      Format        // 输出格式：pcap 或 pcapng，默认 pcapng
	OutputPath  string        // 输出文件路径，不填则写入 Writer（为空则丢弃）
	Writer      io.Writer     // 自定义输出，优先级高于 OutputPath
	Filter      Filter        // BPF 过滤器配置

	LinkType uint32 // pcap 网络类型/pcapng 接口 link type，默认 1(ETHERNET)

	expr       string // tcpdump 表达式（WithExpr 设置，New 时编译）
	invalidRaw bool

	// Linux 性能选项
	TPacketV3 bool // 启用 PACKET_RX_RING
	BlockSize int  // TPacket block 大小
	NumBlocks int  // TPacket block 数量
	FrameSize int  // TPacket frame 大小
}

// Filter 支持预编译 BPF 过滤指令。
type Filter struct {
	Instructions []bpf.Instruction
	Raw          []bpf.RawInstruction
}

type Capture struct {
	cfg       Config
	sources   []source
	writer    packetWriter
	stopOnce  sync.Once
	closeOnce sync.Once
	closeErr  error
}

type source struct {
	name     string
	index    int
	handle   rawcap.Handle
	writerID uint32
	loopback bool
}

type packetWriter interface {
	WritePacket(src source, packet *rawcap.Packet) error
	Close() error
}

var (
	openLiveFn  = rawcap.OpenLive
	ifaceByName = net.InterfaceByName
)

// New 创建捕获器，未启动读取，需调用 Run。
func New(cfg Config) (*Capture, error) {
	cfg = normalizeConfig(cfg)
	if cfg.invalidRaw {
		return nil, fmt.Errorf("capture: truncated BPF instruction")
	}
	if cfg.expr != "" {
		if len(cfg.Filter.Raw) > 0 || len(cfg.Filter.Instructions) > 0 {
			return nil, fmt.Errorf("capture: conflicting filter expression and instructions")
		}
		insns, err := CompileExpr(cfg.expr, int(cfg.LinkType))
		if err != nil {
			return nil, err
		}
		cfg.Filter.Instructions = append(cfg.Filter.Instructions, insns...)
	}

	if len(cfg.Interfaces) == 0 {
		return nil, fmt.Errorf("capture: at least one interface required")
	}
	if cfg.Format == FormatPCAP && len(cfg.Interfaces) > 1 {
		return nil, fmt.Errorf("capture: pcap format supports only one interface")
	}

	var (
		sources  []source
		closeFns []func() error
	)

	for _, name := range cfg.Interfaces {
		iface, err := ifaceByName(name)
		if err != nil {
			closeAll(closeFns)
			return nil, fmt.Errorf("capture: lookup interface %s: %w", name, err)
		}

		handle, err := openLiveFn(name, rawcap.Config{
			SnapLen:     cfg.SnapLen,
			Promiscuous: cfg.Promiscuous,
			Timeout:     cfg.Timeout,
			BufferSize:  cfg.BufferSize,
			TPacketV3:   cfg.TPacketV3,
			BlockSize:   cfg.BlockSize,
			NumBlocks:   cfg.NumBlocks,
			FrameSize:   cfg.FrameSize,
		})
		if err != nil {
			closeAll(closeFns)
			return nil, fmt.Errorf("capture: open %s: %w", name, err)
		}
		closeFns = append(closeFns, handle.Close)

		filter := cfg.Filter
		loopback := false
		if native, ok := handle.(interface{ LinkType() uint32 }); ok {
			linkType := native.LinkType()
			loopback = linkType == 0
			if cfg.expr != "" {
				switch linkType {
				case 0:
					filter.Instructions = loopbackFilter(filter.Instructions)
				case LinkTypeEN10MB:
				default:
					closeAll(closeFns)
					return nil, fmt.Errorf("capture: expression unsupported on link type %d: %w", linkType, rawcap.ErrFilterNotSupported)
				}
			}
		}
		if err := attachFilterIfAny(handle, filter); err != nil {
			closeAll(closeFns)
			return nil, fmt.Errorf("capture: attach filter on %s: %w", name, err)
		}

		sources = append(sources, source{
			name:     name,
			index:    iface.Index,
			handle:   handle,
			loopback: loopback,
		})
	}

	writer, err := buildWriter(cfg, sources)
	if err != nil {
		closeAll(closeFns)
		return nil, err
	}
	return &Capture{cfg: cfg, sources: sources, writer: writer}, nil
}

// Run 启动捕获，直到 ctx 取消或发生错误。
func (c *Capture) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Unblock reads first. The writer stays live until all workers finish.
	stop := context.AfterFunc(ctx, c.stopHandles)
	defer stop()

	errCh := make(chan error, len(c.sources))
	var wg sync.WaitGroup

	for _, src := range c.sources {
		wg.Go(func() {
			if err := c.captureLoop(ctx, src); err != nil {
				errCh <- err
				cancel()
			}
		})
	}

	wg.Wait()
	close(errCh)
	c.stopHandles()

	for err := range errCh {
		if err != nil {
			_ = c.Close()
			return err
		}
	}

	return c.Close()
}

func (c *Capture) captureLoop(ctx context.Context, src source) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		pkt, err := src.handle.ReadPacket()
		if err != nil {
			if errors.Is(err, rawcap.ErrHandleClosed) || ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, rawcap.ErrReadTimeout) {
				continue // 读超时：可重试
			}
			return fmt.Errorf("capture: read %s: %w", src.name, err)
		}
		if pkt == nil || len(pkt.Data) == 0 {
			continue
		}

		if c.writer != nil {
			if err := c.writer.WritePacket(src, pkt); err != nil {
				if errors.Is(err, rawcap.ErrHandleClosed) {
					return nil
				}
				return fmt.Errorf("capture: write %s: %w", src.name, err)
			}
		}
	}
}

// Close 关闭所有句柄与输出。
func (c *Capture) Close() error {
	c.closeOnce.Do(func() {
		c.stopHandles()
		if c.writer != nil {
			c.closeErr = c.writer.Close()
		}
	})
	return c.closeErr
}

func (c *Capture) stopHandles() {
	c.stopOnce.Do(func() {
		for _, src := range c.sources {
			_ = src.handle.Close()
		}
	})
}

func normalizeConfig(cfg Config) Config {
	if cfg.SnapLen <= 0 {
		cfg.SnapLen = rawcap.DefaultSnapLen
	}
	// Bound idle reads even on systems where closing a descriptor from a
	// second goroutine does not interrupt a blocking receive.
	if cfg.Timeout <= 0 {
		cfg.Timeout = 250 * time.Millisecond
	}
	if cfg.BufferSize <= 0 {
		cfg.BufferSize = rawcap.DefaultBufferSize
	}
	if cfg.Format == "" {
		cfg.Format = FormatPCAPNG
	}
	if cfg.LinkType == 0 {
		cfg.LinkType = 1 // LINKTYPE_ETHERNET
	}
	return cfg
}

func closeAll(fns []func() error) {
	for _, fn := range fns {
		_ = fn()
	}
}

func buildWriter(cfg Config, sources []source) (packetWriter, error) {
	if cfg.Writer == nil && cfg.OutputPath == "" {
		return nil, nil
	}

	var w io.Writer
	var closer io.Closer

	if cfg.Writer != nil {
		w = cfg.Writer
		if c, ok := w.(io.Closer); ok {
			closer = c
		}
	} else {
		file, err := os.Create(cfg.OutputPath)
		if err != nil {
			return nil, fmt.Errorf("capture: create output: %w", err)
		}
		w = file
		closer = file
	}

	if cfg.Format == FormatPCAP && len(sources) > 0 && sources[0].loopback {
		cfg.LinkType = 0
	}
	writer, err := pcap.NewWriter(w, pcap.WithFormat(cfg.Format),
		pcap.WithSnapLen(uint32(cfg.SnapLen)), pcap.WithLinkType(cfg.LinkType))
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, err
	}
	for i := range sources {
		linkType := cfg.LinkType
		if sources[i].loopback {
			linkType = 0
		}
		id, err := writer.AddInterface(linkType, uint32(cfg.SnapLen))
		if err != nil {
			_ = writer.Close()
			return nil, err
		}
		sources[i].writerID = id
	}
	return &captureWriter{writer: writer}, nil
}
