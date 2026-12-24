package main

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/junjiewwang/kiri-link/docker/capture"
	"github.com/junjiewwang/kiri-link/docker/internal/dataplane"
)

func ipv4Packet(protocol byte) []byte {
	b := make([]byte, 20)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8], b[9] = 64, protocol
	copy(b[12:16], []byte{192, 168, 252, 2})
	copy(b[16:20], []byte{172, 19, 0, 3})
	return b
}

// The VM serves the same read-only API shapes as the host, so the dashboard
// and MCP need no translation for /api/vm/capture.
func TestVMCaptureAPI(t *testing.T) {
	var ring capture.Ring
	s := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	s.SetCapture(&ring)

	rec := httptest.NewRecorder()
	s.handleCapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture", nil))
	var body struct {
		Enabled bool           `json:"enabled"`
		Latest  uint64         `json:"latest"`
		Packets []capture.Meta `json:"packets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || body.Enabled || body.Latest != 0 || len(body.Packets) != 0 {
		t.Fatalf("empty disabled ring: status=%d body=%+v", rec.Code, body)
	}

	ring.SetEnabled(true)
	ring.Note(ipv4Packet(6), 20, capture.DirUDPToVM)
	rec = httptest.NewRecorder()
	s.handleCapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture?since=0&limit=1", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Enabled || body.Latest != 1 || len(body.Packets) != 1 ||
		body.Packets[0].Direction != capture.DirUDPToVM || body.Packets[0].Protocol != "TCP" {
		t.Fatalf("unexpected capture state: %+v", body)
	}

	rec = httptest.NewRecorder()
	s.handleCaptureExport(rec, httptest.NewRequest(http.MethodGet, "/api/capture/export", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.tcpdump.pcap" ||
		binary.LittleEndian.Uint32(rec.Body.Bytes()[:4]) != 0xa1b2c3d4 {
		t.Fatalf("export status=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, handler := range []http.HandlerFunc{s.handleCapture, s.handleCaptureExport} {
		rec = httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/api/capture", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("write method should be refused, got %d", rec.Code)
		}
	}

	// A server without a ring must say so, not answer an empty ring that
	// looks like a working capture with no traffic.
	without := NewVMHTTPServer(nil, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	rec = httptest.NewRecorder()
	without.handleCapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("no ring should be 404, got %d", rec.Code)
	}
}

// The only way to turn the VM's ring on is the existing desired-state channel,
// which carries the host's `capture on` line. Periodic reconciles converge to
// the last desired state too.
func TestDesiredStateTogglesVMCapture(t *testing.T) {
	var ring capture.Ring
	reconciler := NewAutoReconciler(nil, nil, &ring)
	s := NewVMHTTPServer(reconciler, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	s.SetCapture(&ring)

	put := func(state string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleDesiredState(rec, httptest.NewRequest(http.MethodPut, "/api/desired-state", strings.NewReader(state)))
		var body struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.OK {
			t.Fatalf("PUT %s: status=%d body=%s err=%v", state, rec.Code, rec.Body.String(), err)
		}
	}
	put(`{"routes":[],"iptables_pairs":[],"capture":true}`)
	if !ring.Enabled() {
		t.Fatal("desired capture=true did not turn the ring on")
	}
	if err := reconciler.Reconcile("periodic"); err != nil {
		t.Fatal(err)
	}
	if !ring.Enabled() {
		t.Fatal("a periodic reconcile lost the desired switch")
	}
	put(`{"routes":[],"iptables_pairs":[]}`)
	if ring.Enabled() {
		t.Fatal("an absent capture line must turn the ring off")
	}
	if _, latest := ring.Snapshot(0, 0); latest != 0 {
		t.Fatalf("a switch-only desired state should not record packets, latest=%d", latest)
	}
}

// The VM compiles the host's expression with the same parser, so a VM-side
// capture keeps the same packets as the host one.
func TestDesiredStateAppliesCaptureFilter(t *testing.T) {
	var ring capture.Ring
	reconciler := NewAutoReconciler(nil, nil, &ring)
	s := NewVMHTTPServer(reconciler, "127.0.0.1", 0, dataplane.NameNetstack, nil, nil, nil)
	s.SetCapture(&ring)
	put := func(state string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleDesiredState(rec, httptest.NewRequest(http.MethodPut, "/api/desired-state", strings.NewReader(state)))
		var body struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.OK {
			t.Fatalf("PUT %s: %s", state, rec.Body.String())
		}
	}
	put(`{"routes":[],"iptables_pairs":[],"capture":true,"capture_filter":"tcp and dst port 8080","capture_snaplen":64}`)
	if ring.SnapLen() != 64 {
		t.Fatalf("the VM's snaplen should follow the session: %d", ring.SnapLen())
	}
	if !ring.Enabled() {
		t.Fatal("the VM ring should be on")
	}
	pkt := func(port uint16) []byte {
		p := make([]byte, 24)
		copy(p, ipv4Packet(6))
		binary.BigEndian.PutUint16(p[22:24], port)
		return p
	}
	ring.Note(pkt(8080), 24, capture.DirUDPToVM)
	ring.Note(pkt(2522), 24, capture.DirUDPToVM)
	if events, _ := ring.Snapshot(0, 0); len(events) != 1 || events[0].DstPort != 8080 {
		t.Fatalf("the expression should filter on the VM too: %+v", events)
	}
	if err := reconciler.UpdateDesiredState(DesiredNetworkState{
		Capture: true, CaptureFilter: "bogus",
	}); err == nil {
		t.Fatal("an invalid expression should be reported by the reconcile")
	}
	if ring.Enabled() {
		t.Fatal("an invalid expression must not leave the capture running")
	}
	if err := reconciler.Reconcile("periodic"); err == nil {
		t.Fatal("a periodic reconcile should report the invalid expression")
	}
}
