package dataplane

import (
	"net/netip"
	"testing"
)

func TestPrefixOfNamesTheAllowedNetwork(t *testing.T) {
	d, err := NewDestinations([]string{"172.18.0.0/16", "172.19.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]string{
		"172.18.0.5": "172.18.0.0/16",
		"172.19.1.2": "172.19.0.0/16",
	} {
		p, ok := d.PrefixOf(netip.MustParseAddr(addr))
		if !ok || p.String() != want {
			t.Errorf("PrefixOf(%s) = %v, %v; want %s", addr, p, ok, want)
		}
		if !d.Reachable(netip.MustParseAddr(addr)) {
			t.Errorf("Reachable(%s) = false; PrefixOf found it", addr)
		}
	}
	if _, ok := d.PrefixOf(netip.MustParseAddr("10.0.0.1")); ok {
		t.Error("an unlisted address has a prefix")
	}
}

func TestTrafficCountsBytesByPrefix(t *testing.T) {
	d, err := NewDestinations([]string{"172.18.0.0/16", "172.19.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := d.PrefixOf(netip.MustParseAddr("172.18.0.5"))
	b, _ := d.PrefixOf(netip.MustParseAddr("172.19.0.2"))
	var tr Traffic
	tr.note(a, false, 100)
	tr.note(a, true, 40)
	tr.note(b, false, 7)

	views := tr.View(d.Prefixes())
	if len(views) != 2 {
		t.Fatalf("views = %+v; want both prefixes", views)
	}
	want := map[string]TrafficView{
		"172.18.0.0/16": {Network: "172.18.0.0/16", InBytes: 100, OutBytes: 40},
		"172.19.0.0/16": {Network: "172.19.0.0/16", InBytes: 7},
	}
	for _, v := range views {
		if v != want[v.Network] {
			t.Errorf("%s = %+v; want %+v", v.Network, v, want[v.Network])
		}
	}
}

// A packet through the stack counts bytes both in the global totals and in the
// allowed network it belongs to; the answer counts on the way out.
func TestNetstackCountsBytesAndTraffic(t *testing.T) {
	s := startNetstack(t, nil)
	pkt := tcpPacket(hostAddr, ctrAddr, 40000, 80, 100, 0, flagSYN, nil)
	s.in <- pkt
	reply := s.collect(t, "SYN-ACK", isTCPWith(flagSYN))

	stats := s.n.Stats()
	if stats.InBytes < uint64(len(pkt)) {
		t.Errorf("in_bytes = %d; want at least the %d-byte SYN", stats.InBytes, len(pkt))
	}
	if stats.OutBytes < uint64(len(reply)) {
		t.Errorf("out_bytes = %d; want at least the %d-byte answer", stats.OutBytes, len(reply))
	}
	views := s.n.Traffic()
	if len(views) != 1 || views[0].Network != "172.19.0.0/16" {
		t.Fatalf("traffic = %+v; want the allowed network", views)
	}
	if views[0].InBytes < uint64(len(pkt)) || views[0].OutBytes < uint64(len(reply)) {
		t.Errorf("traffic = %+v; want both directions counted", views[0])
	}
}
