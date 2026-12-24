package capture

import (
	"encoding/binary"
	"testing"
)

func filterMeta() Meta {
	return Meta{Src: "172.17.0.5", Dst: "192.168.252.2", SrcPort: 40000, DstPort: 8080, Protocol: "TCP"}
}

func TestParseFilterMatches(t *testing.T) {
	meta := filterMeta()
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{"", true},
		{"ip", true},
		{"tcp", true},
		{"udp", false},
		{"not udp", true},
		{"tcp port 8080", true},
		{"tcp and dst port 8080", true},
		{"src port 8080", false},
		{"src port 40000", true},
		{"host 172.17.0.5", true},
		{"src host 172.17.0.5", true},
		{"dst host 172.17.0.5", false},
		{"net 172.17.0.0/16", true},
		{"src net 192.168.0.0/16", false},
		{"proto 6", true},
		{"tcp or udp", true},
		{"(tcp and port 8080) or udp", true},
		{"(tcp and port 80) or udp", false},
		{"not (udp or port 2522)", true},
		{"tcp and not port 2522 and net 172.17.0.0/16", true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			f, err := ParseFilter(tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Matches(meta); got != tc.want {
				t.Fatalf("Matches = %t, want %t", got, tc.want)
			}
			if f.String() != tc.expr {
				t.Fatalf("String = %q, want %q", f.String(), tc.expr)
			}
		})
	}
}

func TestParseFilterRejects(t *testing.T) {
	for _, expr := range []string{
		"(", ")", "tcp and", "not", "src", "port", "port abc", "port 99999",
		"host ::1", "net 172.17.0.5/33", "bogus", "tcp) or udp",
		"((((((((((tcp))))))))))", string(make([]byte, 300)),
	} {
		t.Run(expr[:min(len(expr), 20)], func(t *testing.T) {
			if _, err := ParseFilter(expr); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// The filter decides before the packet's bytes are copied, so a filtered-out
// packet is neither in the snapshot nor in the pcap.
func TestRingFilterKeepsOnlyMatchingPackets(t *testing.T) {
	var r Ring
	f, err := ParseFilter("tcp and dst port 8080 and not port 2522")
	if err != nil {
		t.Fatal(err)
	}
	r.SetFilter(f)
	r.SetEnabled(true)
	pkt := func(dport uint16) []byte {
		p := ipv4Packet(6, 0, 4)
		binary.BigEndian.PutUint16(p[22:24], dport)
		return p
	}
	r.Note(pkt(8080), 24, DirHostToUDP)
	r.Note(pkt(2522), 24, DirHostToUDP)
	events, latest := r.Snapshot(0, 0)
	if len(events) != 1 || events[0].DstPort != 8080 || latest != 1 {
		t.Fatalf("unexpected events %+v latest=%d", events, latest)
	}
	if len(r.PCAP()) != 24+16+24 {
		t.Fatal("a filtered-out packet reached the pcap export")
	}
	r.SetFilter(nil)
	r.Note(pkt(2522), 24, DirHostToUDP)
	if events, _ := r.Snapshot(0, 0); len(events) != 2 {
		t.Fatalf("a nil filter should match everything: %+v", events)
	}
}
