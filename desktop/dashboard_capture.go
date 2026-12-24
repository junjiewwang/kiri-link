package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/junjiewwang/kiri-link/docker/capture"
)

// The host's capture API is the shared ring's read-only handlers. Enabling the
// feature is a config line, never an HTTP write on this endpoint, since the
// loopback API has no authentication.
func handleAPICapture(w http.ResponseWriter, r *http.Request) {
	captureRing.Handle(w, r)
}

func handleAPICaptureExport(w http.ResponseWriter, r *http.Request) {
	captureRing.HandleExport(w, r)
}

// captureStateView is what the dashboard needs to render the switch and scope.
func captureStateView() map[string]any {
	s := captureSessionView()
	return map[string]any{
		"feature":  captureFeature.Load(), // the `capture on` config line
		"running":  s.Running,             // this session's start/stop
		"target":   s.Target,
		"filter":   s.Filter,
		"enabled":  captureRing.Enabled(), // the host ring's actual state
		"examples": []string{"tcp and not port 2522", "src host 172.17.0.5", "net 172.17.0.0/16 and dst port 8080"},
	}
}

// handleAPICaptureState GET/PUT /api/capture/state: the session-scoped
// start/stop and its tcpdump-like scope. The feature must be enabled in the
// config first; stopping is always allowed.
func handleAPICaptureState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, captureStateView())
	case http.MethodPut:
		var req struct {
			Running *bool  `json:"running"`
			Target  string `json:"target"`
			Filter  string `json:"filter"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, map[string]any{"ok": false, "message": "请求体不是合法的 JSON"})
			return
		}
		if req.Running == nil {
			writeJSON(w, map[string]any{"ok": false, "message": "缺少 running"})
			return
		}
		if !*req.Running {
			stopCaptureSession()
			applyCaptureSession()
			syncDesiredStateAsync("capture-run")
			writeJSON(w, captureStateView())
			return
		}
		if !captureFeature.Load() {
			writeJSON(w, map[string]any{"ok": false, "message": "抓包功能未启用：请先在配置页启用"})
			return
		}
		target := req.Target
		if target == "" {
			target = captureTargetBoth
		}
		if !validCaptureTarget(target) {
			writeJSON(w, map[string]any{"ok": false, "message": "target 只能是 host、vm 或 both"})
			return
		}
		filter := strings.TrimSpace(req.Filter)
		if _, err := capture.ParseFilter(filter); err != nil {
			writeJSON(w, map[string]any{"ok": false, "message": "抓包表达式无效: " + err.Error()})
			return
		}
		captureSession.Lock()
		if captureSession.Running && (captureSession.Target != target || captureSession.Filter != filter) {
			captureSession.Unlock()
			writeJSON(w, map[string]any{"ok": false, "message": "请先停止抓包再修改范围"})
			return
		}
		captureSession.captureScope = captureScope{Running: true, Target: target, Filter: filter}
		captureSession.Unlock()
		applyCaptureSession()
		syncDesiredStateAsync("capture-run")
		writeJSON(w, captureStateView())
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
