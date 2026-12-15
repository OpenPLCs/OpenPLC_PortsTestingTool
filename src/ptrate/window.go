package ptrate

import "time"

// A Sample is one reading of a cumulative byte counter at a board tick. Tick
// is the board's millisecond clock (the frame's t=), which is uint32 and
// wraps; Bytes is a total since the session started (rx_bytes for a download,
// tx_bytes for an upload).
type Sample struct {
	Tick  uint32
	Bytes uint64
}

// WindowKbit measures a transfer rate in kbit/s over a fixed window that opens
// after a warm-up, from a series of cumulative byte-counter readings. It is
// the one measurement the plan steps (ptseq) and T4-11 (ethload) share, so the
// two never disagree on the same link (decision 254).
//
// It first finds where the counter started to move: a board fresh from reset
// spends seconds on DHCP and the PC's connect, and those idle frames would
// otherwise be counted as transfer time (0.52 MB/s reported for a 4.7 link,
// 2026-12-13). From that moment it drops the first warmup - TCP opens its send
// window slowly - and measures the next window. A frame past the window's far
// edge does not count, so a late burst cannot inflate the rate.
//
// ok is false when the readings do not cover a whole window (the counter never
// moved, or fewer than two readings fall inside it): the caller reports a run
// that was too short, not a slow link.
func WindowKbit(samples []Sample, warmup, window time.Duration) (uint64, bool) {
	if len(samples) < 2 {
		return 0, false
	}
	// Movement start: the last reading still at the first reading's value, so
	// the warm-up is timed from when bytes actually began to flow.
	base := samples[0].Bytes
	moved := -1
	for i := 1; i < len(samples); i++ {
		if samples[i].Bytes > base {
			moved = i
			break
		}
	}
	if moved < 0 {
		return 0, false // the counter never moved
	}
	anchor := samples[moved-1].Tick

	// Relative milliseconds from the anchor; uint32 subtraction carries across
	// one tick wrap, and a window is a few seconds, far short of the ~49-day
	// wrap period.
	rel := func(tick uint32) uint64 { return uint64(tick - anchor) }
	startMS := uint64(warmup / time.Millisecond)
	endMS := uint64((warmup + window) / time.Millisecond)

	first, last := -1, -1
	for i := moved - 1; i < len(samples); i++ {
		r := rel(samples[i].Tick)
		if first < 0 && r >= startMS {
			first = i
		}
		if r <= endMS {
			last = i
		}
	}
	if first < 0 || last <= first {
		return 0, false // the readings do not span the window
	}
	dt := rel(samples[last].Tick) - rel(samples[first].Tick)
	if dt == 0 || samples[last].Bytes < samples[first].Bytes {
		return 0, false
	}
	return Kbit(samples[last].Bytes-samples[first].Bytes, dt), true
}
