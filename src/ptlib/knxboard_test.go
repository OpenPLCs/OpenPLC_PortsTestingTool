package ptlib

import "testing"

// 清除 counts the board's half from that moment on, so the inverted-check
// notice (crc_inv > 0) goes away with the table (user 2026-12-16).
func TestKNXBoardSinceClear(t *testing.T) {
	raw := KNXBoard{Bus: "ok", VCC: 1, CRCRaw: 10, CRCInv: 3, CRCBad: 50, Acks: 7, Hidden: 4, Pulses: 900, PPS: 30, WAvg: 35}
	base := raw
	got := raw.since(base)
	if got.CRCInv != 0 || got.CRCBad != 0 || got.CRCRaw != 0 || got.Acks != 0 || got.Hidden != 0 || got.Pulses != 0 {
		t.Fatalf("right after clearing the counters should read 0: %+v", got)
	}
	if got.Bus != "ok" || got.VCC != 1 || got.PPS != 30 || got.WAvg != 35 {
		t.Fatalf("the state fields are the board's own, not counted: %+v", got)
	}
	raw.CRCInv, raw.CRCBad = 4, 52
	got = base.under(raw)
	if got != base {
		t.Fatalf("counters still above the base keep it")
	}
	if s := raw.since(base); s.CRCInv != 1 || s.CRCBad != 2 {
		t.Fatalf("after clearing only what came since counts: %+v", s)
	}
	// The board started its counts again (a new session): no negatives.
	restarted := KNXBoard{CRCInv: 1}
	if b := base.under(restarted); b != (KNXBoard{}) {
		t.Fatalf("a counter below the base drops the base: %+v", b)
	}
}
