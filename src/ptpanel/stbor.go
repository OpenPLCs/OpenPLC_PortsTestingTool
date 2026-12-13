package ptpanel

// Automatic BOR: when a powered board appears behind the registered ST-Link,
// PortTool reads its brownout-reset level over the ST-Link and, if it is not 3
// (2.7 V, the level the board needs), sets it to 3 automatically with our own
// option-byte code (src/stlinkusb), without asking (user 2026-12-07: 「BOR 根据
// 芯片自动设置，不用提醒」). The UI says nothing in the normal case; only a failure
// shows the short word 「BOR 没设上」 with the reason behind the "?". Every change
// is written to the panel log so it is traceable. Decision 218, TODO-fixture 124.

import (
	"fmt"
	"sync"

	"PortTool/src/stlinkusb"
)

// ensureBORReal is the real option-byte write; tests replace it so no probe is
// touched. On a test instance the fake probe source is used instead (fakeEnsureBOR).
var ensureBORReal = func(sn string) (stlinkusb.BORResult, error) {
	return stlinkusb.EnsureBOR(sn)
}

// fakeBORState models the BOR level of fake probes across polls, so a browser
// test (T4-02) can see the automatic set take effect and stay set. Test instance
// only; keyed by the fake probe's serial number.
var (
	fakeBORMu    sync.Mutex
	fakeBORState = map[string]int{}
)

// fakeEnsureBOR models the option-byte write for a fake probe: a board below 3
// is set to 3 (unless the spec marks it as failing), and the level then stays
// set for later polls. No hardware is touched.
func fakeEnsureBOR(fp fakeProbe) (stlinkusb.BORResult, error) {
	fakeBORMu.Lock()
	defer fakeBORMu.Unlock()
	cur, seen := fakeBORState[fp.SN]
	if !seen {
		cur = fp.BOR
	}
	res := stlinkusb.BORResult{SN: fp.SN, UID: fp.UID, LevBefore: cur, LevAfter: cur}
	if cur == 3 {
		res.OK = true
		return res, nil
	}
	if fp.BORFail {
		return res, fmt.Errorf("fake probe: BOR cannot be set (test)")
	}
	fakeBORState[fp.SN] = 3
	res.LevAfter = 3
	res.Changed = true
	res.OK = true
	return res, nil
}

// ensureBORForProbe reads and, if needed, sets BOR_LEV to 3 on the board behind
// the ST-Link with serial sn, at most once per board (keyed by chip UID). It runs
// automatically, logs any change, and records a failure for the connection zone's
// short word. It never blocks the flow: a failure is reported, not fatal.
func (s *Server) ensureBORForProbe(sn, uid string) {
	if sn == "" {
		return
	}
	key := uid
	if key == "" {
		key = "sn:" + sn
	}
	c := &s.conn
	c.mu.Lock()
	if c.bor.handled == nil {
		c.bor.handled = map[string]bool{}
	}
	if c.bor.handled[key] {
		c.mu.Unlock()
		return
	}
	c.bor.handled[key] = true
	c.mu.Unlock()

	var (
		res stlinkusb.BORResult
		err error
	)
	if fp, ok := fakeProbeBySN(sn); ok {
		res, err = fakeEnsureBOR(fp)
	} else {
		res, err = ensureBORReal(sn)
	}

	c.mu.Lock()
	if err != nil {
		c.bor.failed = true
		c.bor.uid = uid
		c.bor.reason = msgOf(err)
	} else {
		c.bor.failed = false
		c.bor.reason = msg{}
	}
	c.mu.Unlock()

	switch {
	case err != nil:
		// Keep the handled flag set so the per-second poll does not hammer a
		// failing board; an explicit re-select clears it (resetBORFor).
		s.say(m("go.stflow.bor_failed_log", "uid", uidTail(borUID(uid, sn)), "detail", err.Error()))
	case res.Changed:
		s.say(m("go.stflow.bor_set_log", "from", res.LevBefore, "uid", uidTail(borUID(uid, sn))))
	}
}

// resetBORFor lets an explicit ST-Link select retry BOR on a board that failed
// before, so a person who fixes the cause and re-selects gets another attempt
// (the per-second poll does not retry, to avoid hammering a bad board).
func (s *Server) resetBORFor(uid, sn string) {
	key := uid
	if key == "" {
		key = "sn:" + sn
	}
	c := &s.conn
	c.mu.Lock()
	if c.bor.handled != nil {
		delete(c.bor.handled, key)
	}
	c.mu.Unlock()
}

// borUID picks the chip UID for the log line, falling back to the serial number
// when the UID could not be read.
func borUID(uid, sn string) string {
	if uid != "" {
		return uid
	}
	return sn
}
