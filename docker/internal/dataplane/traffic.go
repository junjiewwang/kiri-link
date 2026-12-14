package dataplane

import (
	"net/netip"
	"sync"
	"sync/atomic"
)

// TrafficView is one allowed network's cumulative bytes, as the status reports
// it. The dashboard differentiates two snapshots into a rate.
type TrafficView struct {
	Network  string `json:"network"`
	InBytes  uint64 `json:"in_bytes"`
	OutBytes uint64 `json:"out_bytes"`
}

type trafficCounter struct {
	in, out atomic.Uint64
}

// Traffic counts bytes by the allowed prefix an address belongs to. Prefixes
// come from Destinations, so changing the allowed set needs no reset here.
type Traffic struct {
	counters sync.Map // netip.Prefix -> *trafficCounter
}

func (t *Traffic) note(prefix netip.Prefix, outbound bool, n uint64) {
	v, _ := t.counters.LoadOrStore(prefix, &trafficCounter{})
	c := v.(*trafficCounter)
	if outbound {
		c.out.Add(n)
	} else {
		c.in.Add(n)
	}
}

// View reports every allowed prefix, including ones with no traffic yet.
func (t *Traffic) View(prefixes []netip.Prefix) []TrafficView {
	out := make([]TrafficView, 0, len(prefixes))
	for _, p := range prefixes {
		view := TrafficView{Network: p.String()}
		if v, ok := t.counters.Load(p); ok {
			c := v.(*trafficCounter)
			view.InBytes, view.OutBytes = c.in.Load(), c.out.Load()
		}
		out = append(out, view)
	}
	return out
}

// srcOf is the source address of an IPv4 packet the stack is about to send.
func srcOf(pkt []byte) netip.Addr {
	return netip.AddrFrom4([4]byte(pkt[12:16]))
}
