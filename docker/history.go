package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The connector keeps one hour of the cumulative counters inside the
// container's writable layer (no volume). A deploy replaces the container, so
// the file is lost then; a plain restart of the same container keeps it.
const (
	HistoryLimit       = 240
	HistoryTTL         = time.Hour
	HistoryInterval    = 15 * time.Second
	DefaultHistoryPath = "/var/lib/kiri-link/history.json"
)

// TrafficBytes is one allowed network's cumulative bytes in a sample.
type TrafficBytes struct {
	In  uint64 `json:"in"`
	Out uint64 `json:"out"`
}

// Sample matches the dashboard's ui.history entry, so the rate charts need no
// other data shape. Epoch separates counter resets after a process restart.
type Sample struct {
	T        int64                   `json:"t"`
	Epoch    uint64                  `json:"epoch,omitempty"`
	In       uint64                  `json:"in"`
	Out      uint64                  `json:"out"`
	InBytes  uint64                  `json:"in_bytes"`
	OutBytes uint64                  `json:"out_bytes"`
	Traffic  map[string]TrafficBytes `json:"traffic"`
}

type SampleFn func() Sample

type historyFile struct {
	Epoch   uint64   `json:"epoch"`
	Samples []Sample `json:"samples"`
}

// History is an in-memory ring of samples persisted atomically as JSON.
// An empty path keeps it memory-only (useful where the filesystem is read-only).
type History struct {
	mu       sync.RWMutex
	path     string
	limit    int
	ttl      time.Duration
	interval time.Duration
	sample   SampleFn
	epoch    uint64
	samples  []Sample
}

func NewHistory(path string, limit int, ttl, interval time.Duration, sample SampleFn) (*History, error) {
	h := &History{path: path, limit: limit, ttl: ttl, interval: interval, sample: sample}
	if err := h.load(); err != nil {
		return nil, err
	}
	return h, nil
}

// Run samples until ctx is done. The first sample is taken immediately so the
// API has something to say before the first tick.
func (h *History) Run(ctx context.Context) {
	h.add()
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.add()
		}
	}
}

// View is a snapshot for the API; callers never hold the lock.
func (h *History) View() historyFile {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return historyFile{Epoch: h.epoch, Samples: append([]Sample(nil), h.samples...)}
}

func (h *History) add() {
	s := h.sample()
	s.T = time.Now().UnixMilli()
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.samples); n > 0 {
		last := h.samples[n-1]
		if s.In < last.In || s.Out < last.Out || s.InBytes < last.InBytes || s.OutBytes < last.OutBytes {
			h.epoch++
		}
	}
	s.Epoch = h.epoch
	h.samples = h.prune(append(h.samples, s))
	if err := h.persist(); err != nil {
		// Sampling must not die because the writable layer is unavailable.
		os.Stderr.WriteString("[HISTORY] " + err.Error() + "\n")
	}
}

func (h *History) prune(samples []Sample) []Sample {
	cutoff := time.Now().Add(-h.ttl).UnixMilli()
	kept := make([]Sample, 0, len(samples))
	for _, s := range samples {
		if s.T >= cutoff {
			kept = append(kept, s)
		}
	}
	if len(kept) > h.limit {
		kept = kept[len(kept)-h.limit:]
	}
	return kept
}

func (h *History) load() error {
	if h.path == "" {
		return nil
	}
	b, err := os.ReadFile(h.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var f historyFile
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	h.epoch, h.samples = f.Epoch, h.prune(f.Samples)
	return nil
}

func (h *History) persist() error {
	if h.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0755); err != nil {
		return err
	}
	b, err := json.Marshal(historyFile{Epoch: h.epoch, Samples: h.samples})
	if err != nil {
		return err
	}
	tmp := h.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, h.path)
}
