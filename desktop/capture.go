package main

import (
	"net"
	"sync"
	"sync/atomic"

	"github.com/junjiewwang/kiri-link/docker/capture"
)

// captureRing mirrors the host TUN's IP packets. The collector, the read-only
// API shapes and the pcap writer live in the shared capture package: the VM
// connector uses the same ring for its netstack's edges.
var captureRing capture.Ring

// Two different switches: the config line says whether the feature is
// available at all, and the session says whether a capture was started. The
// session is in memory only; a service restart leaves the feature as it was
// but always stops collecting.
var captureFeature atomic.Bool

const (
	captureTargetHost = "host"
	captureTargetVM   = "vm"
	captureTargetBoth = "both"
)

type captureScope struct {
	Running bool   `json:"running"`
	Target  string `json:"target"`  // host (TUN), vm (netstack), or both
	Filter  string `json:"filter"`  // a tcpdump-like expression, "" = all
	SnapLen int    `json:"snaplen"` // bytes kept of each packet, 0 = SnapLen
	Limit   int    `json:"limit"`   // stop after this many packets, 0 = no limit
}

var captureSession struct {
	sync.Mutex
	captureScope
}

func captureSessionView() captureScope {
	captureSession.Lock()
	defer captureSession.Unlock()
	return captureSession.captureScope
}

// stopCaptureSession is what disabling the feature does to a running capture.
func stopCaptureSession() {
	captureSession.Lock()
	captureSession.Running = false
	captureSession.Unlock()
}

// applyCaptureSession converges the host ring to feature && running && target.
// The filter is installed before the ring is enabled, so no packet can slip
// through with an old expression.
func applyCaptureSession() {
	v := captureSessionView()
	f, _ := capture.ParseFilter(v.Filter) // validated when the session was set
	captureRing.SetFilter(f)
	captureRing.SetSnapLen(v.SnapLen)
	captureRing.SetLimit(v.Limit, func() {
		stopCaptureSession()
		applyCaptureSession()
		syncDesiredStateAsync("capture-limit")
	})
	captureRing.SetEnabled(captureFeature.Load() && v.Running &&
		(v.Target == captureTargetHost || v.Target == captureTargetBoth))
}

// captureDesired is what the VM's ring should get through the desired state,
// including the same expression the host ring uses.
func captureDesired() (bool, string, int) {
	v := captureSessionView()
	on := captureFeature.Load() && v.Running &&
		(v.Target == captureTargetVM || v.Target == captureTargetBoth)
	if !on {
		return false, "", 0
	}
	return true, v.Filter, v.SnapLen
}

func validCaptureTarget(t string) bool {
	return t == captureTargetHost || t == captureTargetVM || t == captureTargetBoth
}

// markOwnAPI names the VM's API as it is reached over the tunnel, so the
// packets of the host's own requests to it are marked in the ring.
func markOwnAPI() {
	if own, ok := ownAPI(peer, vmHTTPPort); ok {
		captureRing.SetOwn(own)
	}
}

// ownAPI is the VM's API at addr on port; ok is false when there is none.
func ownAPI(addr net.IP, port int) (capture.OwnAPI, bool) {
	v := addr.To4()
	if v == nil || port < 1 || port > 65535 {
		return capture.OwnAPI{}, false
	}
	return capture.NewOwnAPI([4]byte(v), uint16(port)), true
}
