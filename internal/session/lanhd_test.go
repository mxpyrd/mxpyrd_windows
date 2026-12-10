package session

import "testing"

type hdPathConn struct{}

func (hdPathConn) Path() string { return "p2p" }

func TestLanHDSettingsRoundTrip(t *testing.T) {
	in := StreamSettings{MaxWidth: 0, Quality: 80, FPS: 30, MaxKbps: 0, LanHDMbps: 30}
	out, err := decodeStreamSettings(encodeStreamSettings(in))
	if err != nil || out.LanHDMbps != 30 {
		t.Fatalf("got %+v %v", out, err)
	}
	old := encodeStreamSettings(in)[:7] // a v2.1 viewer
	out, err = decodeStreamSettings(old)
	if err != nil || out.LanHDMbps != 0 {
		t.Fatalf("old viewer: %+v %v", out, err)
	}
}

func TestLanHDTarget(t *testing.T) {
	if k := lanHDTarget(30, 1); k != 30000 {
		t.Fatalf("30 Mbps -> %d", k)
	}
	if k := lanHDTarget(30, 1.4); k != 30000 {
		t.Fatalf("ratio above 1 must not raise: %d", k)
	}
	if k := lanHDTarget(100, 0.5); k != 50000 {
		t.Fatalf("QoS 0.5 -> %d", k)
	}
	if k := lanHDTarget(200, 1); k != videoMaxKbpsHD {
		t.Fatalf("ceiling -> %d", k)
	}
}

func TestIsLANConn(t *testing.T) {
	if isLANConn(nil) || isLANConn(hdPathConn{}) {
		t.Fatal("p2p/relay must not count as LAN")
	}
	if !isLANConn(struct{}{}) {
		t.Fatal("plain conn is LAN")
	}
}
