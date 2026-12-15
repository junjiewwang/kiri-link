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
	// Pairs are the gateway's cumulative bytes by "from->to" network pair, so
	// the rate charts of a subnet pair need no other data shape.
	Pairs map[string]TrafficBytes `json:"pairs,omitempty"`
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

// sampleGrid rounds now down to the Unix-epoch-anchored sampling grid, so a
// 15s interval lands on :00/:15/:30/:45 whatever time the process started.
// Samples carry this grid time rather than the few ms of timer jitter.
func sampleGrid(now time.Time, interval time.Duration) time.Time {
	step := interval.Milliseconds()
	if step <= 0 {
		return now
	}
	ms := now.UnixMilli()
	q := ms / step
	if ms < 0 && ms%step != 0 {
		q--
	}
	return time.UnixMilli(q * step)
}

func nextSampleGrid(now time.Time, interval time.Duration) time.Time {
	step := interval.Milliseconds()
	if step <= 0 {
		return now
	}
	return time.UnixMilli(sampleGrid(now, interval).UnixMilli() + step)
}

// Run samples on wall-clock grid points until ctx is done. Recomputing the
// next boundary from time.Now() each round avoids phase drift after a delayed
// tick; a delayed tick stamps the boundary it lands in, never the stale one.
// A fresh container has no samples until the first boundary, which the
// dashboard picks up on its next poll; a restart keeps the restored history.
func (h *History) Run(ctx context.Context) {
	for {
		timer := time.NewTimer(time.Until(nextSampleGrid(time.Now(), h.interval)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			h.addAt(sampleGrid(time.Now(), h.interval))
		}
	}
}

// View is a snapshot for the API; callers never hold the lock.
func (h *History) View() historyFile {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return historyFile{Epoch: h.epoch, Samples: append([]Sample(nil), h.samples...)}
}

func (h *History) add() { h.addAt(time.Now()) }

func (h *History) addAt(at time.Time) {
	s := h.sample()
	s.T = at.UnixMilli()
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.samples); n > 0 {
		last := h.samples[n-1]
		if s.In < last.In || s.Out < last.Out || s.InBytes < last.InBytes || s.OutBytes < last.OutBytes {
			h.epoch++
		}
	}
	s.Epoch = h.epoch
	h.samples = h.prune(append(h.samples, s), at)
	if err := h.persist(); err != nil {
		// Sampling must not die because the writable layer is unavailable.
		os.Stderr.WriteString("[HISTORY] " + err.Error() + "\n")
	}
}

func (h *History) prune(samples []Sample, now time.Time) []Sample {
	cutoff := now.Add(-h.ttl).UnixMilli()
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
	h.epoch, h.samples = f.Epoch, h.prune(f.Samples, time.Now())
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
