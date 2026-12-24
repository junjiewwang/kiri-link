package capture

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

func TestParseMeta(t *testing.T) {
	tcp := ipv4Packet(6, 0, 4)
	binary.BigEndian.PutUint16(tcp[20:22], 54321)
	binary.BigEndian.PutUint16(tcp[22:24], 8080)
	udp := ipv4Packet(17, 0, 8)
	binary.BigEndian.PutUint16(udp[20:22], 53534)
	binary.BigEndian.PutUint16(udp[22:24], 53)
	icmp := ipv4Packet(1, 0, 4)
	fragment := ipv4Packet(6, 1, 4)
	for _, tc := range []struct {
		name                   string
		data                   []byte
		protocol               string
		sport, dport, fragment int
	}{
		{"tcp", tcp, "TCP", 54321, 8080, 0},
		{"udp", udp, "UDP", 53534, 53, 0},
		{"icmp", icmp, "ICMP", 0, 0, 0},
		{"fragment has no ports", fragment, "TCP", 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := ParseMeta(tc.data, len(tc.data), DirHostToUDP)
			if err != nil {
				t.Fatal(err)
			}
			if m.Protocol != tc.protocol || m.SrcPort != tc.sport || m.DstPort != tc.dport ||
				m.Fragment != tc.fragment || m.Src != "172.18.0.5" || m.Dst != "192.168.252.2" ||
				m.Length != len(tc.data) || m.TTL != 64 || m.Direction != DirHostToUDP {
				t.Fatalf("unexpected meta: %+v", m)
			}
		})
	}
}

func TestParseMetaRejects(t *testing.T) {
	short := ipv4Packet(6, 0, 0)[:19]
	v6 := ipv4Packet(6, 0, 4)
	v6[0] = 0x65
	badIHL := ipv4Packet(6, 0, 4)
	badIHL[0] = 0x4f // IHL 60 > packet size
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"short", short},
		{"not ipv4", v6},
		{"bad header length", badIHL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseMeta(tc.data, len(tc.data), DirUDPToHost); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestNoteDisabledIsFree(t *testing.T) {
	var r Ring
	r.Note(ipv4Packet(6, 0, 4), 24, DirHostToUDP)
	packets, latest := r.Snapshot(0, 0)
	if len(packets) != 0 || latest != 0 {
		t.Fatalf("disabled capture recorded events: %+v latest=%d", packets, latest)
	}
}

func TestRingAndSnapshot(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(17, 0, 8)
	for i := 0; i < 3; i++ {
		r.Note(pkt, len(pkt), DirHostToUDP)
	}
	packets, latest := r.Snapshot(0, 0)
	if len(packets) != 3 || latest != 3 {
		t.Fatalf("want 3 events latest=3, got %d latest=%d", len(packets), latest)
	}
	if packets[0].Seq != 1 || packets[2].Seq != 3 || packets[2].Protocol != "UDP" {
		t.Fatalf("unexpected order/content: %+v", packets)
	}
	since, latest2 := r.Snapshot(2, 0)
	if len(since) != 1 || since[0].Seq != 3 || latest2 != 3 {
		t.Fatalf("since=2 should return only seq 3: %+v latest=%d", since, latest2)
	}
	limited, _ := r.Snapshot(0, 2)
	if len(limited) != 2 || limited[0].Seq != 2 {
		t.Fatalf("limit=2 should return the newest two: %+v", limited)
	}
	r.SetEnabled(false)
	r.Note(pkt, len(pkt), DirHostToUDP)
	if _, after := r.Snapshot(0, 0); after != 3 {
		t.Fatalf("turning capture off should stop recording, latest=%d", after)
	}
}

func TestRingCapacity(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, 4)
	for i := 0; i < Capacity+5; i++ {
		r.Note(pkt, len(pkt), DirUDPToHost)
	}
	packets, latest := r.Snapshot(0, 0)
	if len(packets) != Capacity || latest != uint64(Capacity+5) {
		t.Fatalf("ring should keep %d events, latest=%d, got %d/%d",
			Capacity, Capacity+5, len(packets), latest)
	}
	if packets[0].Seq != 6 || packets[len(packets)-1].Seq != uint64(Capacity+5) {
		t.Fatalf("ring should evict the oldest: first=%d last=%d", packets[0].Seq, packets[len(packets)-1].Seq)
	}
}

// The export holds whole packets, so a request and its answer can be read in
// full; only a packet longer than SnapLen is cut, and says so by orig_len.
func TestPCAPKeepsWholePackets(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, 1200)
	copy(pkt[40:], "GET /api/containers HTTP/1.1")
	r.Note(pkt, len(pkt), DirHostToUDP)
	out := r.PCAP()
	if len(out) != 24+16+len(pkt) {
		t.Fatalf("the whole packet should be kept: pcap size %d, want %d", len(out), 24+16+len(pkt))
	}
	record := out[24+16:]
	if string(record[:5]) != string(pkt[:5]) || string(record[40:45]) != "GET /" {
		t.Fatal("the pcap record is not the packet, headers and data alike")
	}
	if orig := binary.LittleEndian.Uint32(out[24+12 : 24+16]); int(orig) != len(pkt) {
		t.Fatalf("orig_len %d, want %d", orig, len(pkt))
	}
}

func TestPCAPTruncatesOnlyBeyondSnapLen(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, SnapLen)
	r.Note(pkt, len(pkt), DirHostToUDP)
	out := r.PCAP()
	if len(out) != 24+16+SnapLen {
		t.Fatalf("unexpected pcap size %d", len(out))
	}
	word := func(i int) uint32 { return binary.LittleEndian.Uint32(out[i*4 : i*4+4]) }
	if word(0) != 0xa1b2c3d4 || binary.LittleEndian.Uint16(out[4:6]) != 2 ||
		binary.LittleEndian.Uint16(out[6:8]) != 4 || word(4) != SnapLen || word(5) != LinkRawIP {
		t.Fatalf("bad pcap header: % x", out[:24])
	}
	if binary.LittleEndian.Uint32(out[24+8:24+12]) != SnapLen ||
		binary.LittleEndian.Uint32(out[24+12:24+16]) != uint32(len(pkt)) {
		t.Fatal("bad pcap record: incl/orig length")
	}
	if string(out[24+16:24+20]) != string(pkt[:4]) {
		t.Fatal("pcap record does not start with the IP header")
	}
}

// A new capture starts empty: what the previous one recorded is neither shown
// nor exported, while the sequence numbers go on and an off switch keeps the
// packets for the export.
func TestTurningOnClearsTheEarlierCapture(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	r.Note(ipv4Packet(6, 0, 4), 24, DirHostToUDP)
	r.SetEnabled(true) // a config re-read: the same capture goes on
	if _, latest := r.Snapshot(0, 0); latest != 1 {
		t.Fatalf("setting the state it already has lost the packet: latest=%d", latest)
	}
	r.SetEnabled(false)
	if len(r.PCAP()) != 24+16+24 {
		t.Fatal("turning capture off should keep its packets for the export")
	}
	r.SetEnabled(true)
	if events, latest := r.Snapshot(0, 0); len(events) != 0 || latest != 1 {
		t.Fatalf("a new capture should start empty with its cursor kept: %+v latest=%d", events, latest)
	}
	if len(r.PCAP()) != 24 {
		t.Fatal("the export should not hold the earlier capture's packets")
	}
	r.Note(ipv4Packet(17, 0, 8), 28, DirUDPToVM)
	if events, _ := r.Snapshot(0, 0); len(events) != 1 || events[0].Seq != 2 {
		t.Fatalf("sequence numbers should go on: %+v", events)
	}
}

func TestHandlers(t *testing.T) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(17, 0, 8)
	r.Note(pkt, len(pkt), DirHostToUDP)
	r.Note(pkt, len(pkt), DirUDPToHost)

	rec := httptest.NewRecorder()
	r.Handle(rec, httptest.NewRequest(http.MethodGet, "/api/capture?since=1&limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body struct {
		Enabled  bool   `json:"enabled"`
		Latest   uint64 `json:"latest"`
		Capacity int    `json:"capacity"`
		Snaplen  int    `json:"snaplen"`
		Packets  []Meta `json:"packets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Enabled || body.Latest != 2 || body.Capacity != Capacity || body.Snaplen != SnapLen {
		t.Fatalf("unexpected state: %+v", body)
	}
	if len(body.Packets) != 1 || body.Packets[0].Seq != 2 || body.Packets[0].Direction != DirUDPToHost {
		t.Fatalf("since=1&limit=1 should return the second event: %+v", body.Packets)
	}

	rec = httptest.NewRecorder()
	r.HandleExport(rec, httptest.NewRequest(http.MethodGet, "/api/capture/export", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/vnd.tcpdump.pcap" {
		t.Fatalf("export status=%d type=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if got := binary.LittleEndian.Uint32(rec.Body.Bytes()[:4]); got != 0xa1b2c3d4 {
		t.Fatalf("export is not classic pcap: %x", got)
	}

	for _, handler := range []http.HandlerFunc{r.Handle, r.HandleExport} {
		rec = httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/api/capture", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("write method should be refused, got %d", rec.Code)
		}
	}
}

// BenchmarkNoteDisabled/Enabled are the per-packet cost of the observation
// point: the disabled path must stay a single atomic load.
func BenchmarkNoteDisabled(b *testing.B) {
	var r Ring
	pkt := ipv4Packet(6, 0, 100)
	for i := 0; i < b.N; i++ {
		r.Note(pkt, len(pkt), DirHostToUDP)
	}
}

func BenchmarkNoteEnabled(b *testing.B) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, 100)
	for i := 0; i < b.N; i++ {
		r.Note(pkt, len(pkt), DirHostToUDP)
	}
}

// BenchmarkNoteEnabledFullSize is the enabled path's cost for a packet as
// large as a ring record keeps, which is what a busy tunnel mostly carries.
func BenchmarkNoteEnabledFullSize(b *testing.B) {
	var r Ring
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, SnapLen-20)
	for i := 0; i < b.N; i++ {
		r.Note(pkt, len(pkt), DirHostToUDP)
	}
}

// The connector's own API crosses the tunnel like any other traffic; its
// packets are recorded and marked, both ways, and nothing else is marked.
func TestOwnAPIIsMarkedNotDropped(t *testing.T) {
	var r Ring
	own := [4]byte{192, 168, 252, 1}
	r.SetOwn(NewOwnAPI(own, 2522))
	r.SetEnabled(true)
	packet := func(dst [4]byte, port uint16) []byte {
		p := ipv4Packet(6, 0, 4)
		copy(p[16:20], dst[:])
		binary.BigEndian.PutUint16(p[22:24], port)
		return p
	}
	toAPI, elsewhere := packet(own, 2522), packet(own, 80)
	r.Note(toAPI, len(toAPI), DirHostToUDP)
	back := ipv4Packet(17, 0, 8)
	copy(back[12:16], own[:])
	binary.BigEndian.PutUint16(back[20:22], 2522)
	r.Note(back, len(back), DirUDPToHost)
	r.Note(elsewhere, len(elsewhere), DirHostToUDP)

	events, _ := r.Snapshot(0, 0)
	if len(events) != 3 {
		t.Fatalf("an API packet must be recorded, not dropped: %+v", events)
	}
	if !events[0].API || !events[1].API || events[2].API {
		t.Fatalf("only the API's packets should be marked: %+v", events)
	}
	r.Reset()
	r.SetEnabled(true)
	r.Note(toAPI, len(toAPI), DirHostToUDP)
	if events, _ = r.Snapshot(0, 0); events[0].API {
		t.Fatal("without an API named, nothing should be marked")
	}
}

// A session's snaplen, count and limit are all visible in the API shapes and
// the pcap header; the limit stops the ring without emptying it.
func TestSnapLenLimitAndCount(t *testing.T) {
	var r Ring
	r.SetSnapLen(64)
	r.SetLimit(2, func() { /* the owner stops the other end */ })
	r.SetEnabled(true)
	pkt := ipv4Packet(6, 0, 200) // 220 bytes, longer than the session snaplen
	for i := 0; i < 5; i++ {
		r.Note(pkt, len(pkt), DirHostToUDP)
	}
	// Note launches the owner's callback; give it a moment to be irrelevant.
	if r.Enabled() {
		t.Fatal("the limit should have stopped the ring")
	}
	events, latest := r.Snapshot(0, 0)
	if len(events) != 2 || latest != 2 || r.Count() != 2 {
		t.Fatalf("want 2 kept packets: events=%+v latest=%d count=%d", events, latest, r.Count())
	}
	pcap := r.PCAP()
	word := func(i int) uint32 { return binary.LittleEndian.Uint32(pcap[i*4 : i*4+4]) }
	if word(4) != 64 || len(pcap) != 24+2*(16+64) {
		t.Fatalf("snaplen should be in the header and the records: header=%d size=%d", word(4), len(pcap))
	}
	if incl, orig := binary.LittleEndian.Uint32(pcap[24+8:24+12]), binary.LittleEndian.Uint32(pcap[24+12:24+16]); incl != 64 || orig != uint32(len(pkt)) {
		t.Fatalf("bad record incl/orig: %d/%d", incl, orig)
	}
	rec := httptest.NewRecorder()
	r.Handle(rec, httptest.NewRequest(http.MethodGet, "/api/capture", nil))
	var body struct {
		Snaplen int `json:"snaplen"`
		Count   int `json:"count"`
		Latest  int `json:"latest"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Snaplen != 64 || body.Count != 2 || body.Latest != 2 {
		t.Fatalf("unexpected state: %+v", body)
	}
}
