package main

import (
	"encoding/binary"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Header-only packet capture for the host TUN loops. It is off unless the
// `capture on` config line is present, and never keeps application payload:
// each event stores at most captureSnapLen bytes so the pcap export can be
// read by tcpdump without exposing sensitive data.
const (
	captureCapacity = 2000
	captureSnapLen  = 96
	pcapLinkRawIP   = 101 // LINKTYPE_RAW: raw IP packets, no link-layer header
)

type packetMeta struct {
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
}

type capturedPacket struct {
	meta    packetMeta
	data    []byte
	origLen int
	sec     uint32
	usec    uint32
}

var (
	captureOn    atomic.Bool
	captureMu    sync.Mutex
	captureBuf   = make([]capturedPacket, captureCapacity)
	captureHead  int
	captureCount int
	captureSeq   uint64
)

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

// parsePacketMeta reads the IPv4 header and the TCP/UDP ports when present.
// Only IPv4 is supported (see LIMITATIONS.md); fragments without the first
// fragment have no ports.
func parsePacketMeta(data []byte, n int, direction string) (packetMeta, error) {
	if n < 20 {
		return packetMeta{}, fmt.Errorf("packet too small: %d bytes", n)
	}
	if data[0]>>4 != 4 {
		return packetMeta{}, fmt.Errorf("not IPv4: version %d", data[0]>>4)
	}
	ihl := int(data[0]&0x0f) * 4
	if ihl < 20 || n < ihl {
		return packetMeta{}, fmt.Errorf("invalid IPv4 header length %d", ihl)
	}
	m := packetMeta{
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

// captureNote is called on every packet in both directions. The atomic check
// keeps the disabled path to a single load.
func captureNote(data []byte, n int, direction string) {
	if !captureOn.Load() {
		return
	}
	meta, err := parsePacketMeta(data, n, direction)
	if err != nil {
		return
	}
	keep := n
	if keep > captureSnapLen {
		keep = captureSnapLen
	}
	cp := make([]byte, keep)
	copy(cp, data[:keep])
	now := time.Now()

	captureMu.Lock()
	defer captureMu.Unlock()
	captureSeq++
	meta.Seq = captureSeq
	meta.Time = now.UTC().Format(time.RFC3339Nano)
	captureBuf[captureHead] = capturedPacket{
		meta:    meta,
		data:    cp,
		origLen: n,
		sec:     uint32(now.Unix()),
		usec:    uint32(now.Nanosecond() / 1000),
	}
	captureHead = (captureHead + 1) % captureCapacity
	if captureCount < captureCapacity {
		captureCount++
	}
}

// captureSnapshot returns events newer than since, oldest first, and the
// latest sequence number. limit is capped by the ring capacity.
func captureSnapshot(since uint64, limit int) ([]packetMeta, uint64) {
	captureMu.Lock()
	defer captureMu.Unlock()
	latest := captureSeq
	if limit <= 0 || limit > captureCapacity {
		limit = captureCapacity
	}
	start := captureHead - captureCount
	if start < 0 {
		start += captureCapacity
	}
	out := make([]packetMeta, 0, limit)
	for i := 0; i < captureCount; i++ {
		p := captureBuf[(start+i)%captureCapacity]
		if p.meta.Seq > since {
			out = append(out, p.meta)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, latest
}

// capturePCAP writes a classic pcap file (microsecond timestamps) from the
// ring. incl_len is the truncated header-only copy, orig_len the real size.
func capturePCAP() []byte {
	captureMu.Lock()
	defer captureMu.Unlock()
	start := captureHead - captureCount
	if start < 0 {
		start += captureCapacity
	}
	packets := make([]capturedPacket, captureCount)
	for i := range packets {
		packets[i] = captureBuf[(start+i)%captureCapacity]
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
	word(captureSnapLen)
	word(pcapLinkRawIP)
	for _, p := range packets {
		word(p.sec)
		word(p.usec)
		word(uint32(len(p.data)))
		word(uint32(p.origLen))
		out = append(out, p.data...)
	}
	return out
}
