package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryRestoresAndPrunes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	current := uint64(0)
	snapshot := func() Sample {
		current += 10
		return Sample{InBytes: current, Traffic: map[string]TrafficBytes{"172.18.0.0/16": {In: current}}}
	}
	h, err := NewHistory(path, 3, time.Hour, time.Hour, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		h.add()
	}
	view := h.View()
	if len(view.Samples) != 3 {
		t.Fatalf("samples = %d; want the 3 newest", len(view.Samples))
	}
	if view.Samples[0].InBytes != 30 || view.Samples[2].InBytes != 50 {
		t.Errorf("ring = %+v; want 30..50", view.Samples)
	}

	restored, err := NewHistory(path, 3, time.Hour, time.Hour, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if got := restored.View(); len(got.Samples) != 3 || got.Samples[2].InBytes != 50 {
		t.Errorf("restored = %+v; want the same 3 samples", got.Samples)
	}
}

func TestHistoryEpochSeparatesCounterReset(t *testing.T) {
	h, err := NewHistory("", 10, time.Hour, time.Hour, func() Sample { return Sample{} })
	if err != nil {
		t.Fatal(err)
	}
	h.add()
	h.samples[len(h.samples)-1] = Sample{T: time.Now().UnixMilli(), InBytes: 1000, Epoch: 0}
	h.sample = func() Sample { return Sample{InBytes: 5} }
	h.add()
	view := h.View()
	if view.Epoch != 1 || view.Samples[1].Epoch != 1 {
		t.Errorf("epoch = %d, samples = %+v; want a new epoch after the reset", view.Epoch, view.Samples)
	}
}

func TestHistoryTTLExpiresOldSamples(t *testing.T) {
	h, err := NewHistory("", 10, time.Minute, time.Hour, func() Sample { return Sample{} })
	if err != nil {
		t.Fatal(err)
	}
	h.samples = []Sample{
		{T: time.Now().Add(-2 * time.Hour).UnixMilli()},
		{T: time.Now().UnixMilli()},
	}
	h.samples = h.prune(h.samples)
	if len(h.samples) != 1 {
		t.Errorf("kept %d samples; want the recent one only", len(h.samples))
	}
}
