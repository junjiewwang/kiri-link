package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/junjiewwang/kiri-link/docker/capture"
	"github.com/junjiewwang/kiri-link/docker/internal/dataplane"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

type DesiredRoute struct {
	Network string `json:"network"`
	Expose  bool   `json:"expose,omitempty"`
}

type DesiredIptablesPair struct {
	SubnetA string `json:"subnet_a"`
	SubnetB string `json:"subnet_b"`
	Connect bool   `json:"connect"`
}

type DesiredNetworkState struct {
	Routes        []DesiredRoute        `json:"routes"`
	IptablesPairs []DesiredIptablesPair `json:"iptables_pairs"`
	// Capture mirrors the host's `capture on` line to the VM's packet ring.
	// It is a switch, not a write API of its own: the desired-state channel
	// already exists and is the only way the host configures this process.
	Capture bool `json:"capture,omitempty"`
	// CaptureFilter is the host's expression, compiled with the same parser.
	// An older host sends no filter and gets every packet.
	CaptureFilter  string `json:"capture_filter,omitempty"`
	CaptureSnapLen int    `json:"capture_snaplen,omitempty"`
	GeneratedAt    string `json:"generated_at"`
	Source         string `json:"source,omitempty"`
}

type AutoReconcileStatus struct {
	ControlPlaneMode string              `json:"control_plane_mode"`
	Desired          DesiredNetworkState `json:"desired"`
	LastReconcile    string              `json:"last_reconcile"`
	LastError        string              `json:"last_error,omitempty"`
	Unresolved       []string            `json:"unresolved,omitempty"`
}

// DestinationSink receives the networks the host may reach; the user-space
// stack connects to them itself, so nothing is written to iptables or routes.
type DestinationSink interface {
	SetDestinations(cidrs []string) error
}

// PairSink receives the network pairs whose containers reach each other
// through the user-space data plane's bridge gateway.
type PairSink = dataplane.PairSink

// CaptureSink turns the opt-in packet ring on or off.
type CaptureSink interface {
	SetEnabled(bool)
	SetFilter(*capture.Filter)
	SetSnapLen(int)
}

type AutoReconciler struct {
	dest    DestinationSink
	pairs   PairSink
	capture CaptureSink

	mu            sync.RWMutex
	desired       DesiredNetworkState
	lastReconcile time.Time
	lastError     string
	unresolved    []string
}

// NewAutoReconciler reconciles toward a user-space data plane through dest,
// and toward its bridge gateway through pairs. A typed nil pointer is taken
// as the nil interface it means.
func NewAutoReconciler(dest DestinationSink, pairs PairSink, captures ...CaptureSink) *AutoReconciler {
	if d, ok := dest.(*dataplane.Destinations); ok && d == nil {
		dest = nil
	}
	if p, ok := pairs.(*dataplane.Gateway); ok && p == nil {
		pairs = nil
	}
	return &AutoReconciler{dest: dest, pairs: pairs, capture: firstCaptureSink(captures)}
}

func firstCaptureSink(captures []CaptureSink) CaptureSink {
	if len(captures) > 0 {
		return captures[0]
	}
	return nil
}

func (r *AutoReconciler) Start() {
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			_ = r.Reconcile("periodic")
		}
	}()
}

func (r *AutoReconciler) UpdateDesiredState(state DesiredNetworkState) error {
	normalized := normalizeDesiredState(state)
	r.mu.Lock()
	r.desired = normalized
	r.mu.Unlock()
	return r.Reconcile("desired-state-update")
}

func (r *AutoReconciler) DesiredState() DesiredNetworkState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return copyDesiredState(r.desired)
}

func (r *AutoReconciler) Status() AutoReconcileStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	status := AutoReconcileStatus{
		ControlPlaneMode: "single",
		Desired:          copyDesiredState(r.desired),
		Unresolved:       append([]string{}, r.unresolved...),
	}
	if !r.lastReconcile.IsZero() {
		status.LastReconcile = r.lastReconcile.Format(time.RFC3339)
	}
	if r.lastError != "" {
		status.LastError = r.lastError
	}
	return status
}

func (r *AutoReconciler) Reconcile(reason string) error {
	return r.reconcileDestinations(reason)
}

// reconcileDestinations gives a user-space data plane the desired routes as
// the networks the host may reach, and its bridge gateway the connected
// network pairs. Nothing is written to iptables or to the routing table.
func (r *AutoReconciler) reconcileDestinations(reason string) error {
	desired := r.DesiredState()
	var errs []error
	// Every reconcile, periodic ones included, converges the switch to the
	// last desired state the host sent. No HTTP write can turn capture on.
	if r.capture != nil {
		filter, filterErr := capture.ParseFilter(desired.CaptureFilter)
		if filterErr != nil {
			errs = append(errs, fmt.Errorf("capture filter: %w", filterErr))
		} else {
			r.capture.SetFilter(filter)
			r.capture.SetSnapLen(desired.CaptureSnapLen)
		}
		r.capture.SetEnabled(desired.Capture && filterErr == nil)
	}
	var networks []string
	for _, route := range desired.Routes {
		if route.Network != "" {
			networks = append(networks, route.Network)
		}
	}
	var pairs []dataplane.SubnetPair
	for _, pair := range desired.IptablesPairs {
		if !pair.Connect {
			continue
		}
		subnets, err := dataplane.NewSubnetPair(pair.SubnetA, pair.SubnetB)
		if err != nil {
			errs = append(errs, err) // said, and left out: the others still go
			continue
		}
		pairs = append(pairs, subnets)
	}
	var err error
	if r.dest != nil {
		if err = r.dest.SetDestinations(networks); err != nil {
			err = fmt.Errorf("destinations: %w", err)
		}
	}
	if r.pairs != nil {
		if pairErr := r.pairs.SetPairs(pairs); pairErr != nil {
			errs = append(errs, fmt.Errorf("network pairs: %w", pairErr))
		}
	}
	err = errors.Join(append([]error{err}, errs...)...)
	r.recordReconcileResult(nil, err)
	if debug {
		fmt.Printf("[AUTO] reconcile destinations: reason=%s networks=%d pairs=%d err=%v\n", reason, len(networks), len(pairs), err)
	}
	return err
}

func (r *AutoReconciler) recordReconcileResult(unresolved []string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastReconcile = time.Now()
	r.unresolved = append([]string{}, unresolved...)
	if err != nil {
		r.lastError = err.Error()
	} else {
		r.lastError = ""
	}
}

func normalizeDesiredState(state DesiredNetworkState) DesiredNetworkState {
	normalized := DesiredNetworkState{
		Capture:        state.Capture,
		CaptureFilter:  state.CaptureFilter,
		CaptureSnapLen: state.CaptureSnapLen,
		GeneratedAt:    state.GeneratedAt,
		Source:         state.Source,
	}

	routeSet := make(map[string]bool)
	for _, route := range state.Routes {
		network := normalizeCIDR(route.Network)
		if network == "" || routeSet[network] {
			continue
		}
		routeSet[network] = true
		normalized.Routes = append(normalized.Routes, DesiredRoute{Network: network, Expose: route.Expose})
	}
	sort.Slice(normalized.Routes, func(i, j int) bool {
		return normalized.Routes[i].Network < normalized.Routes[j].Network
	})

	pairSet := make(map[string]bool)
	for _, pair := range state.IptablesPairs {
		a, b := canonicalSubnetPair(pair.SubnetA, pair.SubnetB)
		if a == "" || b == "" {
			continue
		}
		key := a + "|" + b
		pairSet[key] = pair.Connect
	}
	for key, connect := range pairSet {
		parts := strings.SplitN(key, "|", 2)
		normalized.IptablesPairs = append(normalized.IptablesPairs, DesiredIptablesPair{
			SubnetA: parts[0],
			SubnetB: parts[1],
			Connect: connect,
		})
	}
	sort.Slice(normalized.IptablesPairs, func(i, j int) bool {
		if normalized.IptablesPairs[i].SubnetA != normalized.IptablesPairs[j].SubnetA {
			return normalized.IptablesPairs[i].SubnetA < normalized.IptablesPairs[j].SubnetA
		}
		if normalized.IptablesPairs[i].SubnetB != normalized.IptablesPairs[j].SubnetB {
			return normalized.IptablesPairs[i].SubnetB < normalized.IptablesPairs[j].SubnetB
		}
		return !normalized.IptablesPairs[i].Connect && normalized.IptablesPairs[j].Connect
	})
	return normalized
}

func copyDesiredState(src DesiredNetworkState) DesiredNetworkState {
	data, _ := json.Marshal(src)
	var dst DesiredNetworkState
	_ = json.Unmarshal(data, &dst)
	return dst
}

func normalizeCIDR(raw string) string {
	_, ipNet, err := net.ParseCIDR(strings.TrimSpace(raw))
	if err != nil || ipNet == nil {
		return ""
	}
	return ipNet.String()
}

func canonicalSubnetPair(subnetA, subnetB string) (string, string) {
	a := normalizeCIDR(subnetA)
	b := normalizeCIDR(subnetB)
	if a == "" || b == "" {
		return "", ""
	}
	if a <= b {
		return a, b
	}
	return b, a
}
