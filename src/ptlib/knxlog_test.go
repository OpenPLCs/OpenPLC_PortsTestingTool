package ptlib

import (
	"testing"
	"time"

	"PortTool/src/knxusb"
)

// The KNX window's one pairing (decision 260): every telegram on the bus is
// one entry, its cells and its conclusion from the same pairing.

var knxT0 = time.Date(2026, 12, 16, 10, 21, 0, 0, time.UTC)

func knxAt(ms int) time.Time { return knxT0.Add(time.Duration(ms) * time.Millisecond) }

const knxBoardIA = 0xFFFA // 15.15.250

func knxTel(src uint16, ga string, val byte) knxusb.Telegram {
	a, _ := knxusb.ParseGA(ga)
	return knxusb.GroupWrite(src, a, val)
}

func oneEntry(t *testing.T, l *knxLog) KNXEntry {
	t.Helper()
	es := l.entries()
	if len(es) != 1 {
		t.Fatalf("want one entry, got %d: %v", len(es), es)
	}
	return es[0]
}

func wantCells(t *testing.T, e KNXEntry, from, bRx, bTx, pRx, pTx, say string) {
	t.Helper()
	if e.From != from || e.BRx != bRx || e.BTx != bTx || e.PRx != pRx || e.PTx != pTx || e.Say != say {
		t.Errorf("entry %v\nwant from=%s b_rx=%s b_tx=%s p_rx=%s p_tx=%s say=%s", e, from, bRx, bTx, pRx, pTx, say)
	}
}

func dtOf(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestKNXLogBoardSendReadBackAndPC(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(knxBoardIA, "1/1/1", 1)
	l.boardTx(knxAt(0), tel, "BC FF FA", true, true)
	wantCells(t, oneEntry(t, l), KNXFromBoard, KNXWait, KNXSent, KNXWait, "", KNXSayWait)
	l.boardRx(knxAt(0), tel, "BC FF FA", false, false, true) // its own, read back
	l.ack("ack")
	l.pcRx(knxAt(23), tel, false)
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromBoard, KNXSelf, KNXSent, KNXGot, "", KNXSayBoardOK)
	if dtOf(e.PDT) != 23 || dtOf(e.BDT) != 0 || e.Ack != "ack" || e.Src != "15.15.250" {
		t.Errorf("PC +%d ms, read back +%d ms, ack %q, src %s; want +23, +0, ack, 15.15.250", dtOf(e.PDT), dtOf(e.BDT), e.Ack, e.Src)
	}
	if l.matched != 1 || l.missing != 0 {
		t.Errorf("matched %d missing %d", l.matched, l.missing)
	}
	// Settled later: nothing changes, the conclusion holds.
	l.settle(knxAt(2500), true)
	wantCells(t, oneEntry(t, l), KNXFromBoard, KNXSelf, KNXSent, KNXGot, "", KNXSayBoardOK)
}

func TestKNXLogReadBackBeforeTheBoardsReport(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(knxBoardIA, "1/1/1", 1)
	l.boardRx(knxAt(0), tel, "r", false, false, true)
	l.boardTx(knxAt(5), tel, "r", true, true)
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromBoard, KNXSelf, KNXSent, KNXWait, "", KNXSayWait)
}

func TestKNXLogBoardRepeatsFoldedPCMissing(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(knxBoardIA, "1/1/1", 1)
	l.boardTx(knxAt(0), tel, "r", true, true)
	l.boardRx(knxAt(0), tel, "r", false, false, true)
	l.boardRx(knxAt(40), tel, "r", true, false, true) // repeats: nobody acknowledged
	l.boardRx(knxAt(80), tel, "r", true, false, true)
	if l.settle(knxAt(1999), true) {
		t.Error("settled before the 2 s")
	}
	if !l.settle(knxAt(2000), true) {
		t.Error("not settled after 2 s")
	}
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromBoard, KNXSelf, KNXSent, KNXMiss, "", KNXSayBoardPCMiss)
	if e.Reps != 2 || e.Ack != "none" {
		t.Errorf("reps %d ack %q; want 2 repeats folded and no acknowledge", e.Reps, e.Ack)
	}
	if l.missing != 1 {
		t.Errorf("missing %d", l.missing)
	}
}

func TestKNXLogBoardNotReadBack(t *testing.T) {
	l := newKNXLog(knxT0)
	l.boardTx(knxAt(0), knxTel(knxBoardIA, "1/1/3", 0), "r", true, true)
	l.settle(knxAt(2100), true)
	wantCells(t, oneEntry(t, l), KNXFromBoard, KNXNoSelf, KNXSent, KNXMiss, "", KNXSayBoardNoBus)
}

func TestKNXLogPCNotConnected(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(knxBoardIA, "1/1/1", 1)
	l.boardTx(knxAt(0), tel, "r", true, false)
	l.boardRx(knxAt(1), tel, "r", false, false, false)
	l.ack("ack")
	wantCells(t, oneEntry(t, l), KNXFromBoard, KNXSelf, KNXSent, KNXNoConn, "", KNXSayNoPC)
	l.settle(knxAt(3000), false)
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromBoard, KNXSelf, KNXSent, KNXNoConn, "", KNXSayNoPC)
	if l.missing != 0 {
		t.Error("no interface counted as missing")
	}
	// Another device's telegram the board alone could hear.
	l.boardRx(knxAt(4000), knxTel(0x110C, "3/2/7", 1), "r", false, false, false)
	if e := l.entries()[1]; e.From != KNXFromBus || e.PRx != KNXNoConn || e.Say != KNXSayNoPC {
		t.Errorf("bus telegram with no interface: %v", e)
	}
}

func TestKNXLogPCSendAndBoard(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(0, "1/1/2", 1)
	l.pcTx(knxAt(0), tel, true)
	wantCells(t, oneEntry(t, l), KNXFromPC, KNXWait, "", "", KNXSent, KNXSayWait)
	l.con(tel, true)
	heard := tel
	heard.Src = 0x11FF // the interface's own address
	l.boardRx(knxAt(18), heard, "r", false, false, true)
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromPC, KNXGot, "", "", KNXSent, KNXSayPCOK)
	if e.Con != "ok" || dtOf(e.BDT) != 18 || e.Src != "1.1.255" {
		t.Errorf("con %q, board +%d ms, src %q", e.Con, dtOf(e.BDT), e.Src)
	}
}

// A negative L_Data.con is no device acknowledging (the board never does), not
// a failed send: the board receiving it makes the row good (commit 30f6c50).
func TestKNXLogConNegativeButBoardReceived(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(0, "1/1/2", 1)
	l.pcTx(knxAt(0), tel, true)
	heard := tel
	heard.Src = 0x11FF
	l.boardRx(knxAt(20), heard, "r", false, false, true)
	l.boardRx(knxAt(60), heard, "r", true, false, true) // the interface repeats for want of an ACK
	l.con(tel, false)
	l.settle(knxAt(2500), true)
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromPC, KNXGot, "", "", KNXSent, KNXSayPCOK)
	if e.Con != "fail" || e.Reps != 1 {
		t.Errorf("con %q reps %d", e.Con, e.Reps)
	}
	// Nobody acknowledged and the board missed it: on the bus, the board did not get it.
	l.pcTx(knxAt(3000), tel, true)
	l.con(tel, false)
	l.settle(knxAt(5500), true)
	if e := l.entries()[1]; e.Say != KNXSayPCBoardMiss || e.BRx != KNXMiss || l.missing != 1 {
		t.Errorf("second PC send %v missing %d", e, l.missing)
	}
	// The interface refused the send.
	l.pcTx(knxAt(6000), tel, false)
	if e := l.entries()[2]; e.PTx != KNXUnsent || e.BRx != "" || e.Say != KNXSayPCUnsent {
		t.Errorf("refused PC send %v", e)
	}
}

func TestKNXLogOtherDevices(t *testing.T) {
	l := newKNXLog(knxT0)
	tel := knxTel(0x110C, "3/2/7", 9)
	// The PC first, then the board: one entry.
	l.pcRx(knxAt(0), tel, false)
	l.boardRx(knxAt(12), tel, "r", false, false, true)
	l.ack("ack")
	e := oneEntry(t, l)
	wantCells(t, e, KNXFromBus, KNXGot, "", KNXGot, "", KNXSayBusBoth)
	if dtOf(e.BDT) != 12 || e.PDT != nil || e.Ack != "ack" {
		t.Errorf("board +%d ms, PC dt %v, ack %q", dtOf(e.BDT), e.PDT, e.Ack)
	}
	// The same telegram again later is a new one.
	l.pcRx(knxAt(3000), tel, false)
	l.settle(knxAt(5100), true)
	if es := l.entries(); len(es) != 2 || es[1].Say != KNXSayBusPCOnly || es[1].BRx != KNXMiss {
		t.Errorf("PC-only telegram: %v", es)
	}
	// The board alone; its sender's repeat folds in, from either side.
	l.boardRx(knxAt(6000), tel, "r", false, false, true)
	l.boardRx(knxAt(6040), tel, "r", true, false, true)
	l.pcRx(knxAt(6050), tel, false)
	l.pcRx(knxAt(6060), tel, true)
	if es := l.entries(); len(es) != 3 || es[2].Reps != 1 || es[2].Say != KNXSayBusBoth {
		t.Errorf("repeats: %v", es)
	}
	l.boardRx(knxAt(9000), tel, "r", false, true, true)
	l.settle(knxAt(11100), true)
	if es := l.entries(); len(es) != 4 || es[3].Say != KNXSayBusBoardOnly || !es[3].Inv || es[3].Ack != "none" {
		t.Errorf("board-only telegram: %v", es)
	}
	// Another source with the same address and value is another telegram.
	l.boardRx(knxAt(12000), tel, "r", false, false, true)
	other := tel
	other.Src = 0x1101
	l.pcRx(knxAt(12010), other, false)
	if es := l.entries(); len(es) != 6 {
		t.Errorf("two sources folded into one entry: %v", es)
	}
}

func TestKNXLogBadFramesAndAcks(t *testing.T) {
	l := newKNXLog(knxT0)
	crc := []byte{0xBC, 0xFF, 0xFA, 0x09, 0x01, 0xE1, 0x00, 0x81, 0x2E, 0xCC}
	l.bad(knxAt(0), crc[:9], "BC.FF")
	l.ack("nak") // after a bad frame: goes to nothing
	l.bad(knxAt(10), crc[:6], "BC")
	es := l.entries()
	if len(es) != 2 {
		t.Fatalf("entries %v", es)
	}
	b := es[0]
	if b.From != KNXFromBad || b.BRx != KNXBadRx || b.PRx != KNXNoFwd || b.N != 9 || b.Why != "crc" || b.Say != "bad_crc" || b.Ack != "" {
		t.Errorf("bad frame %v n=%d why=%s", b, b.N, b.Why)
	}
	if es[1].Why != "short" || es[1].Say != "bad_short" {
		t.Errorf("cut-off frame %v", es[1])
	}
	// An acknowledge goes to the telegram just before it, by order, and only one.
	tel := knxTel(0x110C, "3/2/7", 1)
	l.boardRx(knxAt(100), tel, "r", false, false, true)
	l.ack("busy")
	l.ack("ack")
	l.bad(knxAt(5000), make([]byte, 16), "x")
	if es := l.entries(); es[2].Ack != "busy" || es[3].Why != "long" {
		t.Errorf("ack by order: %v / %v", es[2], es[3])
	}
	// Bad frames have their own limit and do not push telegrams out.
	l.badMax, l.telMax = 3, 2
	for i := 0; i < 5; i++ {
		l.bad(knxAt(6000+i), crc[:6], "x")
	}
	n := map[string]int{}
	for _, e := range l.entries() {
		n[e.From]++
	}
	if n[KNXFromBad] != 3 || n[KNXFromBus] != 1 {
		t.Errorf("kept %v, want 3 bad frames and the telegram", n)
	}
}

func TestKNXLogClear(t *testing.T) {
	l := newKNXLog(knxT0)
	l.boardTx(knxAt(0), knxTel(knxBoardIA, "1/1/1", 1), "r", true, true)
	l.clear()
	if len(l.entries()) != 0 || l.waiting() {
		t.Error("clear left entries")
	}
}
