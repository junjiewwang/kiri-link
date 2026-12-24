package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junjiewwang/kiri-link/docker/capture"
)

func ipv4Packet(protocol byte, extra int) []byte {
	b := make([]byte, 20+extra)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	b[8] = 64
	b[9] = protocol
	copy(b[12:16], []byte{172, 18, 0, 5})
	copy(b[16:20], []byte{192, 168, 252, 2})
	return b
}

// The host's handlers are thin adapters: the ring, parser, pcap writer and
// JSON shapes have their own tests in the shared capture package.
func TestHostCaptureHandlers(t *testing.T) {
	captureRing.Reset()
	t.Cleanup(captureRing.Reset)
	captureRing.SetEnabled(true)
	pkt := ipv4Packet(17, 8)
	captureRing.Note(pkt, len(pkt), capture.DirHostToUDP)
	captureRing.Note(pkt, len(pkt), capture.DirUDPToHost)

	rec := httptest.NewRecorder()
	handleAPICapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture?since=1&limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Enabled  bool           `json:"enabled"`
		Latest   uint64         `json:"latest"`
		Capacity int            `json:"capacity"`
		Snaplen  int            `json:"snaplen"`
		Packets  []capture.Meta `json:"packets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Enabled || body.Latest != 2 || body.Capacity != capture.Capacity || body.Snaplen != capture.SnapLen {
		t.Fatalf("unexpected state: %+v", body)
	}
	if len(body.Packets) != 1 || body.Packets[0].Seq != 2 || body.Packets[0].Direction != capture.DirUDPToHost {
		t.Fatalf("since=1&limit=1 should return the second event: %+v", body.Packets)
	}

	rec = httptest.NewRecorder()
	handleAPICaptureExport(rec, httptest.NewRequest(http.MethodGet, "/api/capture/export", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.tcpdump.pcap" {
		t.Fatalf("export status=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if got := binary.LittleEndian.Uint32(rec.Body.Bytes()[:4]); got != 0xa1b2c3d4 {
		t.Fatalf("export is not classic pcap: %x", got)
	}

	for _, handler := range []http.HandlerFunc{handleAPICapture, handleAPICaptureExport} {
		rec = httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/api/capture", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("write method should be refused, got %d", rec.Code)
		}
	}
}

// source=vm must go through the VM reverse proxy's path, and no other source
// may be accepted: the MCP tool is read-only and has no write fallback.
func TestListCapturedPacketsSources(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		writeJSON(w, map[string]any{"enabled": true, "latest": 7, "capacity": capture.Capacity,
			"snaplen": capture.SnapLen, "packets": []capture.Meta{}})
	}))
	defer srv.Close()
	tools := &mcpTools{d: &daemon{base: srv.URL, http: &http.Client{Timeout: time.Second}}}
	for _, tc := range []struct{ source, path string }{
		{"", "/api/capture"},
		{"host", "/api/capture"},
		{"vm", "/api/vm/capture"},
	} {
		_, out, err := tools.listCapturedPackets(context.Background(), nil, captureIn{Source: tc.source, Limit: 3})
		if err != nil || !out.Enabled || out.Latest != 7 {
			t.Fatalf("source=%q: out=%+v err=%v", tc.source, out, err)
		}
	}
	if len(seen) != 3 || seen[0] != "/api/capture" || seen[1] != "/api/capture" || seen[2] != "/api/vm/capture" {
		t.Fatalf("unexpected paths: %v", seen)
	}
	if _, _, err := tools.listCapturedPackets(context.Background(), nil, captureIn{Source: "elsewhere"}); err == nil {
		t.Fatal("an unknown source should be refused")
	}
}

// The page's switch is the `capture on` config line, written through the
// existing basic-config API: on adds it, off removes it, and off is no error
// when it is already absent. A reload applies it to the ring, and only a
// real off-to-on change starts a new, empty capture.
func TestConfigCaptureSwitch(t *testing.T) {
	dir := t.TempDir()
	oldFile := configFile
	configFile = filepath.Join(dir, "kiri-link.conf")
	defer func() { configFile = oldFile }()
	if err := os.WriteFile(configFile, []byte("addr 127.0.0.1/8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	captureRing.Reset()
	t.Cleanup(captureRing.Reset)
	oldFeature := captureFeature.Load()
	captureFeature.Store(false)
	t.Cleanup(func() {
		captureFeature.Store(oldFeature)
		captureSession.Lock()
		captureSession.captureScope = captureScope{}
		captureSession.Unlock()
	})
	put := func(on bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		body, _ := json.Marshal(map[string]bool{"capture": on})
		handleAPIConfigBasic(rec, httptest.NewRequest(http.MethodPut, "/api/config/basic", bytes.NewReader(body)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Fatalf("capture=%t: %d %s", on, rec.Code, rec.Body.String())
		}
	}
	content := func() string {
		b, err := os.ReadFile(configFile)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	state := func(method string, body any) map[string]any {
		t.Helper()
		var raw io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			raw = bytes.NewReader(b)
		}
		rec := httptest.NewRecorder()
		handleAPICaptureState(rec, httptest.NewRequest(method, "/api/capture/state", raw))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", method, rec.Code)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	put(true)
	if !strings.Contains(content(), "capture on") {
		t.Fatalf("capture on was not written: %q", content())
	}
	loadConfig(nil, false)
	if !captureFeature.Load() || captureRing.Enabled() {
		t.Fatal("the feature should be on but no capture started yet")
	}
	if got := state(http.MethodGet, nil); got["feature"] != true || got["running"] != false {
		t.Fatalf("unexpected session state: %+v", got)
	}
	if got := state(http.MethodPut, map[string]any{"running": true}); got["ok"] == false {
		t.Fatal("a running start should be accepted when the feature is on")
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "target": "host", "filter": "udp"}); got["message"] != "请先停止抓包再修改范围" {
		t.Fatalf("scope change while running should be refused: %+v", got)
	}
	// The accepted start used the default scope (both, no filter); change it.
	state(http.MethodPut, map[string]any{"running": false})
	got := state(http.MethodPut, map[string]any{"running": true, "target": "host", "filter": "tcp and dst port 8080"})
	if got["running"] != true || got["target"] != "host" || got["filter"] != "tcp and dst port 8080" || !captureRing.Enabled() {
		t.Fatalf("start with scope: %+v", got)
	}
	if vm, expr, _ := captureDesired(); vm || expr != "" {
		t.Fatal("a host-only target must not ask the VM to capture")
	}
	pkt := ipv4Packet(6, 4)
	binary.BigEndian.PutUint16(pkt[22:24], 8080)
	captureRing.Note(pkt, len(pkt), capture.DirHostToUDP)
	other := ipv4Packet(6, 4)
	binary.BigEndian.PutUint16(other[22:24], 2522)
	captureRing.Note(other, len(other), capture.DirHostToUDP)
	if events, _ := captureRing.Snapshot(0, 0); len(events) != 1 || events[0].DstPort != 8080 {
		t.Fatalf("the expression should filter before the ring: %+v", events)
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "target": "vm"}); got["message"] != "请先停止抓包再修改范围" {
		t.Fatalf("changing the target while running must be refused: %+v", got)
	}
	// Disabling the feature stops a running capture and its VM counterpart.
	put(false)
	put(false) // already off: not an error
	loadConfig(nil, false)
	if captureFeature.Load() || captureRing.Enabled() || captureSessionView().Running {
		t.Fatal("disabling the feature should stop the capture")
	}
	if vm, expr, _ := captureDesired(); vm || expr != "" {
		t.Fatal("the VM must be stopped too")
	}
	if got := state(http.MethodPut, map[string]any{"running": true}); got["message"] != "抓包功能未启用：请先在配置页启用" {
		t.Fatalf("start must be refused while the feature is off: %+v", got)
	}

	// A fresh session after re-enabling starts empty and with no filter.
	put(true)
	loadConfig(nil, false)
	if events, _ := captureRing.Snapshot(0, 0); captureRing.Enabled() || len(events) != 1 {
		t.Fatalf("enabling the feature must not start a capture: %+v", events)
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "filter": "not tcp"}); got["ok"] == false || got["message"] != nil {
		t.Fatalf("a valid expression should be accepted: %+v", got)
	}
	if got := state(http.MethodPut, map[string]any{"running": false}); got["running"] != false {
		t.Fatalf("stop: %+v", got)
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "target": "bogus"}); got["message"] != "target 只能是 host、vm 或 both" {
		t.Fatalf("invalid target: %+v", got)
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "filter": "bogus"}); !strings.Contains(fmt.Sprint(got["message"]), "抓包表达式无效") {
		t.Fatalf("invalid expression: %+v", got)
	}
	if got := state(http.MethodPut, map[string]any{"running": true, "target": "both"}); got["target"] != "both" {
		t.Fatalf("both targets: %+v", got)
	}
	if vm, expr, _ := captureDesired(); !vm || expr != "" {
		t.Fatal("both targets should ask the VM to capture too")
	}
}

// The host names the VM's API as it is reached over the tunnel, and the MCP
// tool leaves those marked packets out unless asked for them.
func TestOwnAPIMarkedOnHostAndHiddenFromMCPByDefault(t *testing.T) {
	captureRing.Reset()
	t.Cleanup(captureRing.Reset)
	own, ok := ownAPI(net.IPv4(192, 168, 252, 1).To4(), 2522)
	if !ok {
		t.Fatal("an IPv4 address and a valid port name an API")
	}
	captureRing.SetOwn(own)
	if _, ok := ownAPI(net.IPv4(192, 168, 252, 1).To4(), 0); ok {
		t.Fatal("port 0 names no API")
	}
	captureRing.SetEnabled(true)
	toAPI := ipv4Packet(6, 4)
	copy(toAPI[16:20], []byte{192, 168, 252, 1})
	binary.BigEndian.PutUint16(toAPI[22:24], 2522)
	captureRing.Note(toAPI, len(toAPI), capture.DirHostToUDP)
	captureRing.Note(ipv4Packet(6, 4), 24, capture.DirHostToUDP)
	events, _ := captureRing.Snapshot(0, 0)
	if len(events) != 2 || !events[0].API || events[1].API {
		t.Fatalf("only the VM API's packet should be marked: %+v", events)
	}

	var raw []byte
	tools := &mcpTools{d: &daemon{base: "http://127.0.0.1:1", http: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
	})}}}
	raw, _ = json.Marshal(map[string]any{"enabled": true, "latest": 2, "packets": events})
	_, out, err := tools.listCapturedPackets(context.Background(), nil, captureIn{})
	if err != nil || len(out.Packets) != 1 || out.Packets[0].Seq != 2 {
		t.Fatalf("default: %+v err=%v", out.Packets, err)
	}
	_, out, err = tools.listCapturedPackets(context.Background(), nil, captureIn{IncludeAPI: true})
	if err != nil || len(out.Packets) != 2 {
		t.Fatalf("include_api: %+v err=%v", out.Packets, err)
	}
}

// roundTrip is a client transport that answers from a function.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// snaplen and -c belong to the session, are validated at the switch, and are
// applied to the host ring before it starts.
func TestCaptureSessionOptions(t *testing.T) {
	captureRing.Reset()
	t.Cleanup(captureRing.Reset)
	old := captureFeature.Load()
	captureFeature.Store(true)
	t.Cleanup(func() {
		captureFeature.Store(old)
		captureSession.Lock()
		captureSession.captureScope = captureScope{}
		captureSession.Unlock()
	})
	put := func(body map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		handleAPICaptureState(rec, httptest.NewRequest(http.MethodPut, "/api/capture/state", bytes.NewReader(b)))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := put(map[string]any{"running": true, "snaplen": 10}); got["message"] != "snaplen 只能是 0（默认 1400）或 20..1500" {
		t.Fatalf("snaplen=%v should be refused: %+v", 10, got)
	}
	if got := put(map[string]any{"running": true, "limit": -1}); got["message"] != "limit 只能是 0（不限）或 1..2000" {
		t.Fatalf("limit=-1 should be refused: %+v", got)
	}
	got := put(map[string]any{"running": true, "target": "host", "snaplen": 64, "limit": 3})
	if got["snaplen"] != float64(64) || got["limit"] != float64(3) || !captureRing.Enabled() {
		t.Fatalf("start with options: %+v", got)
	}
	rec := httptest.NewRecorder()
	handleAPICapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture", nil))
	var ring struct {
		Snaplen int `json:"snaplen"`
		Count   int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ring); err != nil || ring.Snaplen != 64 || ring.Count != 0 {
		t.Fatalf("ring state: %+v err=%v", ring, err)
	}
	for i := 0; i < 5; i++ {
		captureRing.Note(ipv4Packet(6, 100), 120, capture.DirHostToUDP)
	}
	// The limit's callback runs in a goroutine; the ring itself stops at once.
	if captureRing.Enabled() || captureRing.Count() != 3 || len(captureRing.PCAP()) != 24+3*(16+64) {
		t.Fatalf("limit should stop after 3 truncated packets: enabled=%t count=%d", captureRing.Enabled(), captureRing.Count())
	}
}
