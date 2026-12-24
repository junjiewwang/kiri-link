// Package capture is the packet ring shared by the host connector (desktop)
// and the VM connector (docker). It has no dependencies and is off until
// SetEnabled(true) is called. The ring keeps whole packets for the pcap
// export; the JSON events (Meta) carry headers only, so an API reader never
// sees application data. Both processes serve the same JSON and pcap shapes,
// so the dashboard and MCP read either end without a translation layer.
package capture

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// Capacity is how many packets the ring keeps.
	Capacity = 2000
	// SnapLen is the most bytes of a packet that are kept, and the pcap
	// file's snaplen. It is the tunnel's MTU: an export holds complete
	// requests and responses, up to Capacity*SnapLen bytes of memory a ring.
	SnapLen = 1400
	// LinkRawIP is LINKTYPE_RAW: pcap records are raw IP packets, no link layer.
	LinkRawIP = 101
)

// Directions name where a packet was mirrored. Host and VM pairs line up:
// DirHostToUDP crosses the tunnel as DirUDPToVM, and the reverse likewise.
const (
	DirHostToUDP = "TUN->UDP"
	DirUDPToHost = "UDP->TUN"
	DirUDPToVM   = "UDP->NETSTACK"
	DirVMToUDP   = "NETSTACK->UDP"
)

// Meta is one packet's headers, as JSON on /api/capture.
type Meta struct {
	Seq       uint64 `json:"seq"`
	Time      string `json:"time"`
	Direction string `json:"direction"`
	Length    int    `json:"length"`
	Protocol  string `json:"protocol"`
	Src       string `json:"src"`
	Dst       string `json:"dst"`
	SrcPort   int    `json:"src_port,omitempty"`
	DstPort   int    `json:"dst_port,omitempty"`
	TTL       int    `json:"ttl"`
	Fragment  int    `json:"fragment_offset"`
	// API marks a packet of the connector's own API crossing the tunnel: the
	// host reading the VM's status, a desired state being pushed. It is the
	// observer's traffic, recorded like any other and hidden by default.
	API bool `json:"api,omitempty"`
}

// OwnAPI is the address and port where this software's own API answers on the
// tunnel. The ring marks its packets, so a view can tell them from the traffic
// the user is looking at; see Ring.SetOwn.
type OwnAPI struct {
	addr string
	port uint16
}

// NewOwnAPI describes the connector's API at addr, an IPv4 address, on port.
func NewOwnAPI(addr [4]byte, port uint16) OwnAPI {
	return OwnAPI{addr: fmt.Sprintf("%d.%d.%d.%d", addr[0], addr[1], addr[2], addr[3]), port: port}
}

func (a OwnAPI) matches(m Meta) bool {
	return (m.Dst == a.addr && m.DstPort == int(a.port)) || (m.Src == a.addr && m.SrcPort == int(a.port))
}

type record struct {
	meta    Meta
	data    []byte
	origLen int
	sec     uint32
	usec    uint32
}

// Ring is a bounded packet log. Its zero value is ready to use;
// the disabled path of Note is a single atomic load.
type Ring struct {
	on     atomic.Bool
	own    atomic.Pointer[OwnAPI]
	filter atomic.Pointer[Filter]
	snap   atomic.Int64 // most bytes of a packet to keep; 0 = SnapLen
	mu     sync.Mutex
	buf    []record
	limit  int    // stop after this many packets in the session; 0 = no limit
	done   func() // told when the limit was reached
	seen   int    // packets kept in this session

	head  int
	count int
	seq   uint64
}

// SetOwn names the address and port of the connector's own API on the tunnel,
// whose packets are then marked Meta.API. Without one nothing is marked.
func (r *Ring) SetOwn(api OwnAPI) { r.own.Store(&api) }

// SetFilter installs the compiled expression a packet must pass to be kept.
// Nil matches everything. Both ends set it from the same expression.
func (r *Ring) SetFilter(f *Filter) { r.filter.Store(f) }

// SetSnapLen bounds the bytes kept of each packet. It also goes into the pcap
// header, so a file never mixes two lengths: set it before enabling a fresh
// session, whose ring starts empty.
func (r *Ring) SetSnapLen(n int) {
	if n <= 0 {
		r.snap.Store(0)
		return
	}
	r.snap.Store(int64(n))
}

func (r *Ring) SnapLen() int {
	if n := r.snap.Load(); n > 0 {
		return int(n)
	}
	return SnapLen
}

// SetLimit stops the ring after n packets in this session. done runs once,
// outside the ring's lock, so the owner can stop the other end as well.
func (r *Ring) SetLimit(n int, done func()) {
	r.mu.Lock()
	r.limit, r.done = n, done
	r.mu.Unlock()
}

// Count is how many packets the ring holds now. Latest is a session cursor
// that keeps going when the ring is emptied, so it is not a count.
func (r *Ring) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

func protocolName(protocol byte) string {
	switch protocol {
	case 1:
		return "ICMP"
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	default:
		return fmt.Sprintf("Protocol-%d", protocol)
	}
}

// ParseMeta reads the IPv4 header and the TCP/UDP ports when present. Only
// IPv4 is supported; fragments without the first fragment have no ports.
func ParseMeta(data []byte, n int, direction string) (Meta, error) {
	if n < 20 {
		return Meta{}, fmt.Errorf("packet too small: %d bytes", n)
	}
	if data[0]>>4 != 4 {
		return Meta{}, fmt.Errorf("not IPv4: version %d", data[0]>>4)
	}
	ihl := int(data[0]&0x0f) * 4
	if ihl < 20 || n < ihl {
		return Meta{}, fmt.Errorf("invalid IPv4 header length %d", ihl)
	}
	m := Meta{
		Direction: direction,
		Length:    int(binary.BigEndian.Uint16(data[2:4])),
		Protocol:  protocolName(data[9]),
		Src:       fmt.Sprintf("%d.%d.%d.%d", data[12], data[13], data[14], data[15]),
		Dst:       fmt.Sprintf("%d.%d.%d.%d", data[16], data[17], data[18], data[19]),
		TTL:       int(data[8]),
		Fragment:  int(binary.BigEndian.Uint16(data[6:8]) & 0x1fff),
	}
	if m.Fragment == 0 && (data[9] == 6 || data[9] == 17) && n >= ihl+4 {
		m.SrcPort = int(binary.BigEndian.Uint16(data[ihl : ihl+2]))
		m.DstPort = int(binary.BigEndian.Uint16(data[ihl+2 : ihl+4]))
	}
	return m, nil
}

// Enabled reports whether Note records packets.
func (r *Ring) Enabled() bool { return r.on.Load() }

// SetEnabled turns the ring on or off. Turning it on empties what an earlier
// capture recorded, so a new capture never shows a previous one's packets;
// the sequence numbers go on, so a reader's cursor stays valid. Turning it
// off keeps the ring's packets readable, so a just-disabled capture can
// still be exported. Setting the state it already has clears nothing.
func (r *Ring) SetEnabled(on bool) {
	if !on {
		r.on.Store(false)
		return
	}
	if r.on.Swap(true) {
		return // already on: the same capture goes on
	}
	r.mu.Lock()
	r.head, r.count, r.seen = 0, 0, 0
	for i := range r.buf {
		r.buf[i] = record{} // let the packets of the earlier capture go
	}
	r.mu.Unlock()
}

// Note mirrors one packet of both directions at the data plane's edges.
func (r *Ring) Note(data []byte, n int, direction string) {
	if !r.on.Load() {
		return
	}
	meta, err := ParseMeta(data, n, direction)
	if err != nil {
		return
	}
	if f := r.filter.Load(); !f.Matches(meta) {
		return // filtered before the packet's bytes are copied
	}
	if own := r.own.Load(); own != nil && own.matches(meta) {
		meta.API = true
	}
	keep := r.SnapLen()
	if keep > n {
		keep = n
	}
	cp := make([]byte, keep)
	copy(cp, data[:keep])
	now := time.Now()

	r.mu.Lock()
	if r.buf == nil {
		r.buf = make([]record, Capacity)
	}
	r.seq++
	meta.Seq = r.seq
	meta.Time = now.UTC().Format(time.RFC3339Nano)
	r.buf[r.head] = record{
		meta:    meta,
		data:    cp,
		origLen: n,
		sec:     uint32(now.Unix()),
		usec:    uint32(now.Nanosecond() / 1000),
	}
	r.head = (r.head + 1) % Capacity
	if r.count < Capacity {
		r.count++
	}
	r.seen++
	var done func()
	if r.limit > 0 && r.seen >= r.limit {
		r.on.Store(false)
		done, r.done = r.done, nil
	}
	r.mu.Unlock()
	if done != nil {
		go done()
	}
}

// Snapshot returns events newer than since, oldest first, and the latest
// sequence number. limit is capped by the ring capacity.
func (r *Ring) Snapshot(since uint64, limit int) ([]Meta, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	latest := r.seq
	if limit <= 0 || limit > Capacity {
		limit = Capacity
	}
	start := r.head - r.count
	if start < 0 {
		start += Capacity
	}
	out := make([]Meta, 0, limit)
	for i := 0; i < r.count; i++ {
		p := r.buf[(start+i)%Capacity]
		if p.meta.Seq > since {
			out = append(out, p.meta)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, latest
}

// PCAP writes a classic pcap file (microsecond timestamps) from the ring.
// incl_len is the kept copy, a whole packet unless it is longer than SnapLen;
// orig_len the real size.
func (r *Ring) PCAP() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	start := r.head - r.count
	if start < 0 {
		start += Capacity
	}
	packets := make([]record, r.count)
	for i := range packets {
		packets[i] = r.buf[(start+i)%Capacity]
	}

	size := 24
	for _, p := range packets {
		size += 16 + len(p.data)
	}
	out := make([]byte, 0, size)
	word := func(v uint32) { out = append(out, byte(v), byte(v>>8), byte(v>>16), byte(v>>24)) }
	half := func(v uint16) { out = append(out, byte(v), byte(v>>8)) }
	word(0xa1b2c3d4) // magic, little-endian
	half(2)          // version major (2 bytes)
	half(4)          // version minor (2 bytes)
	word(0)          // thiszone
	word(0)          // sigfigs
	word(uint32(r.SnapLen()))
	word(LinkRawIP)
	for _, p := range packets {
		word(p.sec)
		word(p.usec)
		word(uint32(len(p.data)))
		word(uint32(p.origLen))
		out = append(out, p.data...)
	}
	return out
}

// Reset empties the ring and turns it off. It is for tests and startup only:
// a running data plane must not call it while packets are in flight.
func (r *Ring) Reset() {
	r.SetEnabled(false)
	r.own.Store(nil)
	r.filter.Store(nil)
	r.snap.Store(0)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf, r.head, r.count, r.seq, r.seen = nil, 0, 0, 0, 0
	r.limit, r.done = 0, nil
}

// Handle serves GET /api/capture: the state and the packets' header events.
// Enabling capture is a local config line, never an HTTP write, since the
// loopback API has no authentication.
func (r *Ring) Handle(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	since, _ := strconv.ParseUint(req.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
	packets, latest := r.Snapshot(since, limit)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"enabled":  r.Enabled(),
		"latest":   latest,
		"capacity": Capacity,
		"snaplen":  r.SnapLen(),
		"count":    r.Count(),
		"packets":  packets,
	})
}

// HandleExport serves GET /api/capture/export: a classic pcap of the ring.
func (r *Ring) HandleExport(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="kiri-link.pcap"`)
	_, _ = w.Write(r.PCAP())
}
