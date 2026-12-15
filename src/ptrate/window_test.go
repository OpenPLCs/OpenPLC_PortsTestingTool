package ptrate

import (
	"testing"
	"time"
)

// A steady link measured over a window reads its true rate, and the TCP
// slow-start ramp in the warm-up does not drag it down (decision 254).
func TestWindowExcludesWarmUp(t *testing.T) {
	// 500 ms apart, bytes cumulative. The first second ramps slowly, then the
	// link runs at 250000 B/s (= 2000 kbit/s).
	samples := []Sample{
		{Tick: 0, Bytes: 0},      // baseline, nothing has moved
		{Tick: 500, Bytes: 1000}, // movement starts, still slow
		{Tick: 1000, Bytes: 3000},
		// warm-up (1 s from movement start) ends here; the window begins
		{Tick: 1500, Bytes: 128000},
		{Tick: 2000, Bytes: 253000},
		{Tick: 2500, Bytes: 378000},
		{Tick: 3000, Bytes: 503000},
		// window (6 s... here 2 s) ends here
		{Tick: 3500, Bytes: 10000000}, // beyond the window: must be ignored
	}
	kbps, ok := WindowKbit(samples, time.Second, 2*time.Second)
	if !ok {
		t.Fatal("ok=false for a window that is fully covered")
	}
	// 503000-3000 = 500000 B over 2000 ms = 2000 kbit/s.
	if kbps != 2000 {
		t.Errorf("WindowKbit = %d kbit/s, want 2000 (warm-up ramp and the frame past the window must not count)", kbps)
	}
	// Measuring from the first moving frame instead would read far lower.
	whole := Kbit(503000-1000, 2500)
	if whole >= kbps {
		t.Errorf("the warm-up should lift the rate: windowed %d, whole-run %d", kbps, whole)
	}
}

// The window stops at its far edge even when more frames arrive after it.
func TestWindowBoundary(t *testing.T) {
	samples := []Sample{
		{Tick: 0, Bytes: 0},
		{Tick: 1000, Bytes: 100000}, // movement from the start; warm-up 0
		{Tick: 2000, Bytes: 200000},
		{Tick: 3000, Bytes: 300000}, // window edge (0 warm-up + 3 s)
		{Tick: 4000, Bytes: 999999}, // past the edge
	}
	kbps, ok := WindowKbit(samples, 0, 3*time.Second)
	if !ok {
		t.Fatal("ok=false")
	}
	// 300000-0 over 3000 ms = 800 kbit/s; the 4000 ms frame is out.
	if kbps != 800 {
		t.Errorf("WindowKbit = %d, want 800 (frame past the window edge counted?)", kbps)
	}
}

// A counter that never moves, or readings that do not reach the window, give
// ok=false: the caller reports a run too short, not a slow link.
func TestWindowNotEnough(t *testing.T) {
	flat := []Sample{{Tick: 0, Bytes: 500}, {Tick: 1000, Bytes: 500}, {Tick: 2000, Bytes: 500}}
	if _, ok := WindowKbit(flat, time.Second, 6*time.Second); ok {
		t.Error("a counter that never moved must give ok=false")
	}
	short := []Sample{{Tick: 0, Bytes: 0}, {Tick: 500, Bytes: 1000}}
	if _, ok := WindowKbit(short, time.Second, 6*time.Second); ok {
		t.Error("readings that stop before the window must give ok=false")
	}
	if _, ok := WindowKbit(nil, time.Second, time.Second); ok {
		t.Error("no readings must give ok=false")
	}
}

// Board ticks are uint32 milliseconds and wrap; a window straddling the wrap
// still measures correctly.
func TestWindowTickWrap(t *testing.T) {
	near := ^uint32(0) - 400 // 400 ms before the wrap
	at := func(d uint32) uint32 { return near + d }
	samples := []Sample{
		{Tick: at(0), Bytes: 0},
		{Tick: at(500), Bytes: 10000},  // wrapped; movement starts
		{Tick: at(1000), Bytes: 20000}, // warm-up ends
		{Tick: at(2000), Bytes: 145000},
		{Tick: at(3000), Bytes: 270000}, // window edge
	}
	kbps, ok := WindowKbit(samples, time.Second, 2*time.Second)
	if !ok {
		t.Fatal("ok=false across a tick wrap")
	}
	// 270000-20000 = 250000 B over 2000 ms = 1000 kbit/s.
	if kbps != 1000 {
		t.Errorf("WindowKbit across wrap = %d, want 1000", kbps)
	}
}
