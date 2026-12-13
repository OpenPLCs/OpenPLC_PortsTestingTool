package ptpanel

// Detection is an EVENT, not a loop (decision 219). These tests pin the cache and
// event rules: select answers at once and detects in the background, the chip is
// read once per event (the counter), a board-change triggers a re-detect and an
// unchanged board does not.

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

// waitDet polls station 1's detection cache until it is done or the deadline.
func waitDet(t *testing.T, st *Stations) stDetect {
	t.Helper()
	s := st.list[1].srv
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d := s.detView()
		if d.done && !d.Running {
			return d
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("detection did not finish")
	return stDetect{}
}

func TestSelectAnswersAtOnceThenDetects(t *testing.T) {
	isTestInstance = true
	defer func() { isTestInstance = false }()
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=BK,uid=00112233445566778899AABB,class=blank")
	defer os.Unsetenv("PORTTOOL_FAKE_STLINK")

	st := newTestStations(t)
	h := st.Handler()

	before := atomic.LoadInt64(&detectRuns)
	code, out := stCall(t, h, "POST", "/api/stlink/select", map[string]any{"n": 1, "sn": "BK"})
	// The reply is immediate: registration and the cached probe facts, no verdict.
	if code != 200 || out["registered"] != true || out["sn"] != "BK" {
		t.Fatalf("select reply = %d %v, want an immediate registration", code, out)
	}
	if _, has := out["state"]; has {
		t.Fatalf("select must not carry the detection verdict inline: %v", out)
	}

	d := waitDet(t, st)
	if d.State != "needflash" || d.Reason != "blank" || d.Class != stlinkusb.ClassBlank {
		t.Fatalf("cached detection = %+v, want needflash/blank", d)
	}
	if got := atomic.LoadInt64(&detectRuns) - before; got != 1 {
		t.Fatalf("the chip was read %d times for one select, want 1", got)
	}
	// Step 2 is driven off the tile: a blank chip is needflash there too.
	if ts := st.list[1].line.view().State; ts != lnNeedFlash {
		t.Fatalf("tile state = %q, want needflash", ts)
	}
}

func TestDetectionNotOnATimer(t *testing.T) {
	isTestInstance = true
	defer func() { isTestInstance = false }()
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=BK,uid=00112233445566778899AABB,class=blank")
	defer os.Unsetenv("PORTTOOL_FAKE_STLINK")

	st := newTestStations(t)
	h := st.Handler()
	stCall(t, h, "POST", "/api/stlink/select", map[string]any{"n": 1, "sn": "BK"})
	waitDet(t, st)
	runs := atomic.LoadInt64(&detectRuns)

	x := st.list[1].line
	// The board behind the probe has not changed: maybeRedetect must not read the
	// chip again, however many times the station loop calls it.
	for i := 0; i < 20; i++ {
		x.maybeRedetect("BK")
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt64(&detectRuns); got != runs {
		t.Fatalf("an unchanged board was re-read %d times; detection must be event-based", got-runs)
	}
}

func TestBoardChangeTriggersRedetect(t *testing.T) {
	isTestInstance = true
	defer func() { isTestInstance = false }()
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=BK,uid=00112233445566778899AABB,class=blank")
	defer os.Unsetenv("PORTTOOL_FAKE_STLINK")

	st := newTestStations(t)
	h := st.Handler()
	stCall(t, h, "POST", "/api/stlink/select", map[string]any{"n": 1, "sn": "BK"})
	waitDet(t, st)
	runs := atomic.LoadInt64(&detectRuns)

	// A different chip UID appears behind the same probe: the listing changes and
	// a re-detect fires (decision 219). Feed the new UID through the probe listing
	// the cache reads, and point the fake source at the new board.
	s := st.list[1].srv
	s.conn.mu.Lock()
	s.conn.probe.probes = []stlink.Probe{{SN: "BK", Target: "AABBCCDDEEFF00112233445566", Powered: true}}
	s.conn.mu.Unlock()
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=BK,uid=AABBCCDDEEFF00112233445566,class=other_firmware")

	st.list[1].line.maybeRedetect("BK")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && atomic.LoadInt64(&detectRuns) == runs {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt64(&detectRuns) == runs {
		t.Fatalf("a changed board did not trigger a re-detect")
	}
	d := waitDet(t, st)
	if d.UID != "AABBCCDDEEFF00112233445566" {
		t.Fatalf("cache kept the old UID %q after the board changed", d.UID)
	}
}
