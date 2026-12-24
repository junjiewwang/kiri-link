package main

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func ipv4Packet(protocol byte, frag uint16, extra int) []byte {
	b := make([]byte, 20+extra)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
	binary.BigEndian.PutUint16(b[6:8], frag)
	b[8] = 64
	b[9] = protocol
	copy(b[12:16], []byte{172, 18, 0, 5})
	copy(b[16:20], []byte{192, 168, 252, 2})
	return b
}

func TestParsePacketMeta(t *testing.T) {
	tcp := ipv4Packet(6, 0, 4)
	binary.BigEndian.PutUint16(tcp[20:22], 54321)
	binary.BigEndian.PutUint16(tcp[22:24], 8080)
	udp := ipv4Packet(17, 0, 8)
	binary.BigEndian.PutUint16(udp[20:22], 53534)
	binary.BigEndian.PutUint16(udp[22:24], 53)
	icmp := ipv4Packet(1, 0, 4)
	icmp[20], icmp[21] = 8, 0
	fragment := ipv4Packet(6, 1, 4)
	binary.BigEndian.PutUint16(fragment[20:22], 1234)

	for _, tc := range []struct {
		name     string
		data     []byte
		protocol string
		sport    int
		dport    int
		fragment int
	}{
		{"tcp", tcp, "TCP", 54321, 8080, 0},
		{"udp", udp, "UDP", 53534, 53, 0},
		{"icmp", icmp, "ICMP", 0, 0, 0},
		{"fragment has no ports", fragment, "TCP", 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parsePacketMeta(tc.data, len(tc.data), "TUN->UDP")
			if err != nil {
				t.Fatal(err)
			}
			if m.Protocol != tc.protocol || m.SrcPort != tc.sport || m.DstPort != tc.dport ||
				m.Fragment != tc.fragment || m.Src != "172.18.0.5" || m.Dst != "192.168.252.2" ||
				m.Length != len(tc.data) || m.TTL != 64 || m.Direction != "TUN->UDP" {
				t.Fatalf("unexpected meta: %+v", m)
			}
		})
	}
}

func TestParsePacketMetaRejects(t *testing.T) {
	short := ipv4Packet(6, 0, 0)[:19]
	v6 := ipv4Packet(6, 0, 4)
	v6[0] = 0x65
	badIHL := ipv4Packet(6, 0, 4)
	badIHL[0] = 0x4f // IHL 60 > packet size
	for _, tc := range []struct {
		name string
		data []byte
		n    int
	}{
		{"short", short, len(short)},
		{"not ipv4", v6, len(v6)},
		{"bad header length", badIHL, len(badIHL)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parsePacketMeta(tc.data, tc.n, "UDP->TUN"); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func resetCapture(t *testing.T) {
	t.Helper()
	captureMu.Lock()
	captureBuf = make([]capturedPacket, captureCapacity)
	captureHead, captureCount, captureSeq = 0, 0, 0
	captureMu.Unlock()
	captureOn.Store(false)
}

func TestCaptureNoteDisabledIsFree(t *testing.T) {
	resetCapture(t)
	captureNote(ipv4Packet(6, 0, 4), 24, "TUN->UDP")
	packets, latest := captureSnapshot(0, 0)
	if len(packets) != 0 || latest != 0 {
		t.Fatalf("disabled capture recorded events: %+v latest=%d", packets, latest)
	}
}

func TestCaptureRingAndSnapshot(t *testing.T) {
	resetCapture(t)
	captureOn.Store(true)
	pkt := ipv4Packet(17, 0, 8)
	for i := 0; i < 3; i++ {
		captureNote(pkt, len(pkt), "TUN->UDP")
	}
	packets, latest := captureSnapshot(0, 0)
	if len(packets) != 3 || latest != 3 {
		t.Fatalf("want 3 events latest=3, got %d latest=%d", len(packets), latest)
	}
	if packets[0].Seq != 1 || packets[2].Seq != 3 || packets[2].Protocol != "UDP" {
		t.Fatalf("unexpected order/content: %+v", packets)
	}
	since, latest2 := captureSnapshot(2, 0)
	if len(since) != 1 || since[0].Seq != 3 || latest2 != 3 {
		t.Fatalf("since=2 should return only seq 3: %+v latest=%d", since, latest2)
	}
	limited, _ := captureSnapshot(0, 2)
	if len(limited) != 2 || limited[0].Seq != 2 {
		t.Fatalf("limit=2 should return the newest two: %+v", limited)
	}
}

func TestCaptureRingCapacity(t *testing.T) {
	resetCapture(t)
	captureOn.Store(true)
	pkt := ipv4Packet(6, 0, 4)
	for i := 0; i < captureCapacity+5; i++ {
		captureNote(pkt, len(pkt), "UDP->TUN")
	}
	packets, latest := captureSnapshot(0, 0)
	if len(packets) != captureCapacity || latest != uint64(captureCapacity+5) {
		t.Fatalf("ring should keep %d events, latest=%d, got %d/%d",
			captureCapacity, captureCapacity+5, len(packets), latest)
	}
	if packets[0].Seq != 6 || packets[len(packets)-1].Seq != uint64(captureCapacity+5) {
		t.Fatalf("ring should evict the oldest: first=%d last=%d", packets[0].Seq, packets[len(packets)-1].Seq)
	}
}

func TestCapturePCAP(t *testing.T) {
	resetCapture(t)
	captureOn.Store(true)
	pkt := ipv4Packet(6, 0, 100) // longer than snaplen
	captureNote(pkt, len(pkt), "TUN->UDP")
	out := capturePCAP()
	if len(out) != 24+16+captureSnapLen {
		t.Fatalf("unexpected pcap size %d", len(out))
	}
	word := func(i int) uint32 {
		return binary.LittleEndian.Uint32(out[i*4 : i*4+4])
	}
	if word(0) != 0xa1b2c3d4 || word(4) != captureSnapLen || word(5) != pcapLinkRawIP {
		t.Fatalf("bad pcap header: % x", out[:24])
	}
	if binary.LittleEndian.Uint32(out[24+8:24+12]) != captureSnapLen ||
		binary.LittleEndian.Uint32(out[24+12:24+16]) != uint32(len(pkt)) {
		t.Fatalf("bad pcap record: incl/orig length")
	}
	if string(out[24+16:24+20]) != string(pkt[:4]) {
		t.Fatal("pcap record does not start with the IP header")
	}
}

func TestCaptureHandlers(t *testing.T) {
	resetCapture(t)
	captureOn.Store(true)
	pkt := ipv4Packet(17, 0, 8)
	captureNote(pkt, len(pkt), "TUN->UDP")
	captureNote(pkt, len(pkt), "UDP->TUN")

	rec := httptest.NewRecorder()
	handleAPICapture(rec, httptest.NewRequest(http.MethodGet, "/api/capture?since=1&limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Enabled  bool         `json:"enabled"`
		Latest   uint64       `json:"latest"`
		Capacity int          `json:"capacity"`
		Snaplen  int          `json:"snaplen"`
		Packets  []packetMeta `json:"packets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Enabled || body.Latest != 2 || body.Capacity != captureCapacity || body.Snaplen != captureSnapLen {
		t.Fatalf("unexpected state: %+v", body)
	}
	if len(body.Packets) != 1 || body.Packets[0].Seq != 2 || body.Packets[0].Direction != "UDP->TUN" {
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
