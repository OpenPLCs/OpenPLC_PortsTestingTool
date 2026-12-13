package ptpanel

import "testing"

// flashedTile is the tile just after a successful flash (decision 219): back to
// empty, keeping the station number, control port and the shipped version, and
// remembering the version just flashed for R&D step 2's one-time success notice.
func TestFlashedTile(t *testing.T) {
	prev := lineTile{N: 1, State: lnNeedFlash, Want: "1.4.0", Port: "COM7",
		UID: "00FACADE00FACADE00FACADE", FW: "blank", Step: 3, Paused: true}
	got := flashedTile(prev)
	if got.N != 1 || got.State != lnEmpty || got.Want != "1.4.0" || got.Port != "COM7" {
		t.Fatalf("flashedTile kept the wrong base: %+v", got)
	}
	if got.Flashed != "1.4.0" {
		t.Fatalf("Flashed = %q, want the shipped version 1.4.0 for the success notice", got.Flashed)
	}
	// Everything else is cleared: no stale firmware word, step or pause.
	if got.FW != "" || got.UID != "" || got.Step != 0 || got.Paused {
		t.Fatalf("flashedTile left stale fields: %+v", got)
	}
}
