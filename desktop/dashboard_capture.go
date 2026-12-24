package main

import (
	"net/http"
	"strconv"
)

// handleAPICapture is read-only: enabling capture is a local config line,
// never an HTTP write, since the loopback API has no authentication.
func handleAPICapture(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	since, _ := strconv.ParseUint(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	packets, latest := captureSnapshot(since, limit)
	writeJSON(w, map[string]interface{}{
		"enabled":  captureOn.Load(),
		"latest":   latest,
		"capacity": captureCapacity,
		"snaplen":  captureSnapLen,
		"packets":  packets,
	})
}

// handleAPICaptureExport serves a classic pcap of the ring's header-only
// copies; incl_len is truncated to snaplen, orig_len is the real size.
func handleAPICaptureExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="kiri-link.pcap"`)
	_, _ = w.Write(capturePCAP())
}
