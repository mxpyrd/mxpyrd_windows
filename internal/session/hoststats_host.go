package session

import (
	"strings"
	"time"
)

type statsInput struct {
	nativeW, nativeH int
	sentW, sentH     int
	level            int
	maxWidth         int
	quality          int
	fps              int
	ratio            float64
	native           bool
	elapsed          time.Duration
}

// sendStats reports the host's pipeline to the viewer (MsgHostStats).
func (h *Host) sendStats(hs *hostSession, vs *hostVideo, in statsInput) {
	capMs, _ := hs.capTimer.take()
	encMs, encN := hs.encTimer.take()
	s := HostStats{
		NativeW: in.nativeW, NativeH: in.nativeH,
		SentW: in.sentW, SentH: in.sentH,
		Level:     in.level,
		UserW:     int(hs.maxWidth.Load()),
		UserFPS:   int(hs.fps.Load()),
		FPS:       in.fps,
		CaptureMs: capMs,
		EncodeMs:  encMs,
		Backend:   "GDI",
	}
	if in.native {
		s.Backend = "DXGI"
	}
	// v2.2: name the path that really captured the frame. Before, DXGI
	// without driver dirty rectangles (VMs, basic display drivers) showed
	// as GDI because the label followed the dirty-rect source.
	if pr, ok := h.src.(CapturePathReporter); ok {
		switch p := pr.CapturePath(); {
		case strings.HasPrefix(p, "DXGI"):
			s.Backend = "DXGI"
			if !in.native {
				s.Backend = "DXGI（驱动不报变化区域，CPU 比对）"
			}
		case strings.Contains(p, "DXGI 无首帧"):
			s.Backend = "GDI（DXGI 暂无画面）"
		case p != "":
			s.Backend = "GDI"
		}
	}
	if in.elapsed > 0 {
		s.Encoded = float64(encN) / in.elapsed.Seconds()
	}
	on, _, excess, ratio := hs.qos.status()
	s.QoS, s.QueueMs, s.Ratio = on, excess, ratio
	if hd := int(hs.lanHDMbps.Load()); hd > 0 {
		if vs.active() && isLANConn(hs.conn.raw) {
			s.HD = hd
		} else {
			s.HDNo = hd
		}
	}
	if vs.active() {
		s.Codec = CodecName(vs.codec)
		if vs.enc != nil {
			s.Codec = CodecName(vs.encCodec)
			s.Encoder = vs.enc.Name()
			s.Hardware = vs.enc.Hardware()
		}
		s.Kbps = vs.kbps
		s.WidthCap = vs.widthCap
	} else {
		s.Codec = "JPEG"
		s.JPEGQ = in.quality
		s.UserQ = int(hs.jpegQuality.Load())
	}
	if s.SentW < 0 {
		s.SentW, s.SentH = 0, 0
	}
	_ = hs.conn.WriteMsg(MsgHostStats, encodeHostStats(s))
}
