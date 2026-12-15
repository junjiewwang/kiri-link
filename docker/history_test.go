package main

import (
	"context"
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

func TestHistorySampleGridAlignsToWallClock(t *testing.T) {
	at := func(sec, msec int) time.Time {
		return time.Date(2026, 12, 15, 11, 55, sec, msec*int(time.Millisecond), time.UTC)
	}
	cases := []struct{ now, floor, next time.Time }{
		{at(29, 456), at(15, 0), at(30, 0)},
		{at(30, 2), at(30, 0), at(45, 0)},
		{at(44, 999), at(30, 0), at(45, 0)},
		{at(59, 123), at(45, 0), time.Date(2026, 12, 15, 11, 56, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		got := sampleGrid(c.now, HistoryInterval)
		if !got.Equal(c.floor) || got.UnixMilli()%HistoryInterval.Milliseconds() != 0 {
			t.Errorf("sampleGrid(%v) = %v; want %v on the 15s grid", c.now, got, c.floor)
		}
		if next := nextSampleGrid(c.now, HistoryInterval); !next.Equal(c.next) {
			t.Errorf("nextSampleGrid(%v) = %v; want %v", c.now, next, c.next)
		}
	}
	// A zero/sub-millisecond interval must not divide by zero.
	if got := sampleGrid(cases[0].now, 0); !got.Equal(cases[0].now) {
		t.Errorf("sampleGrid with no interval = %v; want %v", got, cases[0].now)
	}
	if got := nextSampleGrid(cases[0].now, 0); !got.Equal(cases[0].now) {
		t.Errorf("nextSampleGrid with no interval = %v; want %v", got, cases[0].now)
	}
}

func TestHistoryRunAlignsSamplesToGrid(t *testing.T) {
	const interval = 100 * time.Millisecond
	h, err := NewHistory("", 20, time.Hour, interval, func() Sample { return Sample{} })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(h.View().Samples) < 3 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("only %d samples before the deadline; want at least 3", len(h.View().Samples))
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	for _, s := range h.View().Samples {
		if s.T%interval.Milliseconds() != 0 {
			t.Errorf("sample T = %d; want a multiple of %d ms", s.T, interval.Milliseconds())
		}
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
	h.samples = h.prune(h.samples, time.Now())
	if len(h.samples) != 1 {
		t.Errorf("kept %d samples; want the recent one only", len(h.samples))
	}
}
