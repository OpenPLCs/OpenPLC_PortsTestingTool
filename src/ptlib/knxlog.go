package ptlib

// The KNX window's telegram log (decision 260, PORTTOOL-FLOW.md C.3.6 "KNX
// 分析" ③): one entry per telegram on the bus, and one per bad frame. This is
// the only pairing - the page draws the entries and matches nothing itself, so
// a cell and the row's conclusion can never disagree.
//
// What each of the four sides (board receives / sends, PC receives / sends)
// made of a telegram is a cell state; the conclusion (Say) follows from the
// cells alone. A sender's repeats and the board reading back its own telegram
// fold into the telegram's entry; an acknowledge octet the board hears goes to
// the telegram it follows, by order.

import (
	"fmt"
	"strings"
	"time"

	"PortTool/src/knxusb"
)

// Who put an entry's telegram on the bus (KNXEntry.From).
const (
	KNXFromBoard = "board"
	KNXFromPC    = "pc"
	KNXFromBus   = "bus" // another device on the bus
	KNXFromBad   = "bad" // a bad frame the board received
)

// Cell states (KNXEntry.BRx / BTx / PRx / PTx). "" is "does not apply".
const (
	KNXGot    = "got"    // received
	KNXMiss   = "miss"   // should have been received, was not within the wait
	KNXWait   = "wait"   // still within the wait
	KNXSelf   = "self"   // board rx of its own telegram: read back
	KNXNoSelf = "noself" // the board did not read its own telegram back
	KNXBadRx  = "bad"    // board rx: a bad frame
	KNXNoConn = "noconn" // PC rx: no interface open
	KNXNoFwd  = "nofwd"  // PC rx of a bad frame: interfaces do not pass them on
	KNXSent   = "sent"
	KNXUnsent = "unsent"
)

// The one-sentence conclusions (KNXEntry.Say); the page words them.
const (
	KNXSayBoardOK      = "board_ok"      // board sent, the PC received it
	KNXSayBoardPCMiss  = "board_pcmiss"  // board sent and read it back, the PC did not receive it
	KNXSayBoardNoBus   = "board_nobus"   // board sent, it never showed on the bus
	KNXSayPCOK         = "pc_ok"         // PC sent, the board received it
	KNXSayPCUnsent     = "pc_unsent"     // the PC's interface did not put it on the bus
	KNXSayPCBoardMiss  = "pc_boardmiss"  // PC sent, the board did not receive it
	KNXSayBusBoth      = "bus_both"      // another device's, both received it
	KNXSayBusPCOnly    = "bus_pconly"    // another device's, only the PC received it
	KNXSayBusBoardOnly = "bus_boardonly" // another device's, only the board received it
	KNXSayWait         = "wait"          // within the 2 s
	KNXSayNoPC         = "nopc"          // no PC interface: the PC's side cannot be told
	KNXSayBadPrefix    = "bad_"          // + KNXEntry.Why: the board received a bad frame
)

// KNXEntry is one telegram on the bus, or one bad frame, as the table shows it.
type KNXEntry struct {
	ID    int    `json:"id"`
	MS    int64  `json:"ms"` // first seen, ms since the session began
	From  string `json:"from"`
	Src   string `json:"src,omitempty"`
	Dst   string `json:"dst,omitempty"`
	APCI  string `json:"apci,omitempty"` // write | read | response | ""
	Value string `json:"value,omitempty"`
	Long  bool   `json:"long,omitempty"` // Value is data octets in hex, not the 6-bit value
	Raw   string `json:"raw,omitempty"`  // board: the octets as reported
	BRx   string `json:"b_rx,omitempty"`
	BTx   string `json:"b_tx,omitempty"`
	PRx   string `json:"p_rx,omitempty"`
	PTx   string `json:"p_tx,omitempty"`
	// BDT / PDT: how long after MS the board / the PC received it, where that
	// says something (the receiving side, or the board's read-back).
	BDT  *int64 `json:"b_dt,omitempty"`
	PDT  *int64 `json:"p_dt,omitempty"`
	Con  string `json:"con,omitempty"`  // PC tx: the interface's L_Data.con, ok | fail (no device acknowledged)
	Ack  string `json:"ack,omitempty"`  // the acknowledge octet the board heard after it: ack | nak | busy | bad | none
	Reps int    `json:"reps,omitempty"` // the sender's repeats folded in
	Inv  bool   `json:"inv,omitempty"`  // board rx: passed its check only with every octet inverted
	N    int    `json:"n,omitempty"`    // bad frame: octets
	Why  string `json:"why,omitempty"`  // bad frame: long | crc | short
	Say  string `json:"say"`
}

type knxEnt struct {
	KNXEntry
	key      string // destination and TPDU
	src      uint16
	srcKnown bool
	at       time.Time
	done     bool // the wait is over: no more pairing
	bReps    int
	pReps    int
	boardSaw bool // the board saw it on the bus, so an acknowledge can follow it
}

// knxLog pairs what both sides report into entries.
type knxLog struct {
	began   time.Time
	wait    time.Duration
	telMax  int // telegram entries kept
	badMax  int // bad frame entries kept
	ents    []*knxEnt
	nextID  int
	last    *knxEnt // the board's latest telegram, for the next acknowledge octet
	matched int     // sends the other side received
	missing int     // sends the other side did not receive
	dropped int     // telegram entries let go of
}

func newKNXLog(began time.Time) *knxLog {
	return &knxLog{began: began, wait: knxMatchWait, telMax: knxRowsMax, badMax: knxBadMax}
}

func (l *knxLog) clear() {
	l.ents, l.last, l.matched, l.missing, l.dropped = nil, nil, 0, 0, 0
}

func knxEntKey(t knxusb.Telegram) string {
	dst, body := knxKey(t)
	return dst + "|" + body
}

func (l *knxLog) ms(at time.Time) int64 { return at.Sub(l.began).Milliseconds() }

func (l *knxLog) add(e *knxEnt) *knxEnt {
	l.nextID++
	e.ID = l.nextID
	e.MS = l.ms(e.at)
	l.ents = append(l.ents, e)
	bad, tel := 0, 0
	for _, x := range l.ents {
		if x.From == KNXFromBad {
			bad++
		} else {
			tel++
		}
	}
	// The oldest of a kind over its limit goes: a burst of bad frames does not
	// push the telegrams out.
	if bad > l.badMax || tel > l.telMax {
		for i, x := range l.ents {
			if (x.From == KNXFromBad) == (bad > l.badMax) {
				if x.From != KNXFromBad {
					l.dropped++
				}
				l.ents = append(l.ents[:i], l.ents[i+1:]...)
				break
			}
		}
	}
	e.Say = knxSay(&e.KNXEntry)
	return e
}

func (l *knxLog) telegram(at time.Time, from string, t knxusb.Telegram, srcKnown bool) *knxEnt {
	e := &knxEnt{at: at, key: knxEntKey(t), src: t.Src, srcKnown: srcKnown}
	e.From, e.Dst, e.APCI, e.Value, e.Long = from, t.DstText(), t.APCI(), t.Value(), len(t.TPDU) > 2
	if srcKnown {
		e.Src = knxusb.IAText(t.Src)
	}
	return e
}

// find is the oldest entry still waiting that this report of t can belong to.
func (l *knxLog) find(at time.Time, t knxusb.Telegram, ok func(*knxEnt) bool) *knxEnt {
	k := knxEntKey(t)
	for _, e := range l.ents {
		if e.done || e.From == KNXFromBad || e.key != k || at.Sub(e.at) > l.wait || (e.srcKnown && e.src != t.Src) {
			continue
		}
		if ok(e) {
			return e
		}
	}
	return nil
}

func (l *knxLog) dt(e *knxEnt, at time.Time) *int64 {
	d := at.Sub(e.at).Milliseconds()
	if d < 0 {
		d = 0
	}
	return &d
}

func (l *knxLog) changed(e *knxEnt) {
	e.Reps = max(e.bReps, e.pReps)
	e.Say = knxSay(&e.KNXEntry)
}

func pcRxState(pcOpen bool) string {
	if pcOpen {
		return KNXWait
	}
	return KNXNoConn
}

// boardTx is the board's !knx.tx: ok is false when its octets read as no telegram.
func (l *knxLog) boardTx(at time.Time, t knxusb.Telegram, raw string, ok, pcOpen bool) {
	if !ok {
		e := &knxEnt{at: at, done: true}
		e.From, e.Raw, e.BTx = KNXFromBoard, raw, KNXUnsent
		l.add(e)
		return
	}
	// The read-back (or the PC) may have come in first: the telegram was taken
	// for another device's until now.
	if e := l.find(at, t, func(e *knxEnt) bool { return e.From == KNXFromBus && e.BTx == "" }); e != nil {
		e.From, e.BTx, e.Raw, e.boardSaw = KNXFromBoard, KNXSent, raw, true
		if e.BRx == KNXGot {
			e.BRx = KNXSelf
		}
		l.last = e
		l.changed(e)
		if e.PRx == KNXGot {
			l.matched++
		}
		return
	}
	e := l.telegram(at, KNXFromBoard, t, true)
	e.Raw, e.BTx, e.BRx, e.PRx, e.boardSaw = raw, KNXSent, KNXWait, pcRxState(pcOpen), true
	l.last = l.add(e)
}

// pcTx is this PC's send: ok is false when the interface refused it.
func (l *knxLog) pcTx(at time.Time, t knxusb.Telegram, ok bool) {
	e := l.telegram(at, KNXFromPC, t, false) // the interface puts in its own source
	e.PTx, e.BRx = KNXSent, KNXWait
	if !ok {
		e.PTx, e.BRx, e.done = KNXUnsent, "", true
	}
	l.add(e)
}

// boardRx is a telegram the board received that passed its check. rep: the
// control octet says it is the sender's repeat.
func (l *knxLog) boardRx(at time.Time, t knxusb.Telegram, raw string, rep, inv, pcOpen bool) {
	if e := l.find(at, t, func(e *knxEnt) bool { return e.BRx == KNXWait }); e != nil {
		// Waiting for the board: the board's own telegram, the PC's, or another
		// device's the PC heard first. Each way the delay says something.
		e.BRx, e.BDT, e.boardSaw = KNXGot, l.dt(e, at), true
		switch e.From {
		case KNXFromBoard:
			e.BRx = KNXSelf
		case KNXFromPC:
			e.src, e.srcKnown, e.Src, e.Raw = t.Src, true, knxusb.IAText(t.Src), raw
			l.matched++
		default:
			e.Raw = raw
		}
		e.Inv = e.Inv || inv
		if rep {
			e.bReps++
		}
		l.last = e
		l.changed(e)
		return
	}
	if rep {
		if e := l.find(at, t, func(e *knxEnt) bool { return e.BRx == KNXGot || e.BRx == KNXSelf }); e != nil {
			e.bReps++
			l.last = e
			l.changed(e)
			return
		}
	}
	e := l.telegram(at, KNXFromBus, t, true)
	e.Raw, e.BRx, e.PRx, e.Inv, e.boardSaw = raw, KNXGot, pcRxState(pcOpen), inv, true
	if rep {
		e.bReps = 1
		e.Reps = 1
	}
	l.last = l.add(e)
}

// pcRx is a telegram this PC's interface passed up (L_Data.ind).
func (l *knxLog) pcRx(at time.Time, t knxusb.Telegram, rep bool) {
	if e := l.find(at, t, func(e *knxEnt) bool { return e.PRx == KNXWait }); e != nil {
		// Waiting for the PC: the board's telegram, or another device's the
		// board heard first.
		e.PRx, e.PDT = KNXGot, l.dt(e, at)
		if e.From == KNXFromBoard {
			l.matched++
		}
		if rep {
			e.pReps++
		}
		l.changed(e)
		return
	}
	if rep {
		if e := l.find(at, t, func(e *knxEnt) bool { return e.PRx == KNXGot }); e != nil {
			e.pReps++
			l.changed(e)
			return
		}
	}
	e := l.telegram(at, KNXFromBus, t, true)
	e.PRx, e.BRx = KNXGot, KNXWait
	if rep {
		e.pReps = 1
		e.Reps = 1
	}
	l.add(e)
}

// bad is a run of octets the board could not make a telegram of.
func (l *knxLog) bad(at time.Time, b []byte, raw string) {
	e := &knxEnt{at: at, done: true}
	e.From, e.Raw, e.N, e.Why = KNXFromBad, raw, len(b), knxBadWhy(b)
	e.BRx, e.PRx = KNXBadRx, KNXNoFwd
	l.last = l.add(e)
}

// ack is an acknowledge octet the board heard: it answers the telegram on the
// bus just before it. A second one, or one after a bad frame, goes to nothing.
func (l *knxLog) ack(kind string) {
	e := l.last
	l.last = nil
	if e == nil || e.From == KNXFromBad || (e.Ack != "" && e.Ack != "none") {
		return
	}
	if kind == "" {
		kind = "bad"
	}
	e.Ack = kind
	l.changed(e)
}

// con is the interface's L_Data.con: it settles the oldest unconfirmed send it describes.
func (l *knxLog) con(t knxusb.Telegram, ok bool) bool {
	k := knxEntKey(t)
	for _, e := range l.ents {
		if e.From == KNXFromPC && e.PTx == KNXSent && e.Con == "" && e.key == k {
			e.Con = "fail"
			if ok {
				e.Con = "ok"
			}
			l.changed(e)
			return true
		}
	}
	return false
}

func (l *knxLog) waiting() bool {
	for _, e := range l.ents {
		if !e.done {
			return true
		}
	}
	return false
}

// settle ends the wait of every entry older than it: what was still awaited
// did not come. True when something changed.
func (l *knxLog) settle(now time.Time, pcOpen bool) bool {
	changed := false
	for _, e := range l.ents {
		if e.done || now.Sub(e.at) < l.wait {
			continue
		}
		e.done, changed = true, true
		if e.BRx == KNXWait {
			e.BRx = KNXMiss
			if e.From == KNXFromBoard {
				e.BRx = KNXNoSelf
			}
			if e.From == KNXFromPC {
				l.missing++
			}
		}
		if e.PRx == KNXWait {
			e.PRx = KNXMiss
			if !pcOpen {
				e.PRx = KNXNoConn
			}
			if e.From == KNXFromBoard && pcOpen {
				l.missing++
			}
		}
		if e.Ack == "" && e.boardSaw {
			e.Ack = "none"
		}
		l.changed(e)
	}
	return changed
}

// entries is the table's copy.
func (l *knxLog) entries() []KNXEntry {
	out := make([]KNXEntry, len(l.ents))
	for i, e := range l.ents {
		out[i] = e.KNXEntry
	}
	return out
}

// knxSay is an entry's one-sentence conclusion, from its cells alone.
func knxSay(e *KNXEntry) string {
	waits := func(s ...string) bool {
		for _, x := range s {
			if x == KNXWait {
				return true
			}
		}
		return false
	}
	switch e.From {
	case KNXFromBad:
		return KNXSayBadPrefix + e.Why
	case KNXFromBoard:
		switch {
		case e.BTx != KNXSent:
			return KNXSayBoardNoBus
		case e.PRx == KNXGot:
			return KNXSayBoardOK
		case waits(e.BRx, e.PRx):
			return KNXSayWait
		case e.BRx == KNXNoSelf:
			return KNXSayBoardNoBus
		case e.PRx == KNXNoConn:
			return KNXSayNoPC
		}
		return KNXSayBoardPCMiss
	case KNXFromPC:
		switch {
		case e.PTx != KNXSent:
			return KNXSayPCUnsent
		case e.BRx == KNXGot:
			return KNXSayPCOK
		case e.BRx == KNXWait:
			return KNXSayWait
		}
		// A negative L_Data.con is no device acknowledging after the repeats,
		// not "not sent" (the board never acknowledges): the board's side tells.
		return KNXSayPCBoardMiss
	}
	switch {
	case waits(e.BRx, e.PRx):
		return KNXSayWait
	case e.PRx == KNXNoConn:
		return KNXSayNoPC
	case e.BRx == KNXGot && e.PRx == KNXGot:
		return KNXSayBusBoth
	case e.PRx == KNXGot:
		return KNXSayBusPCOnly
	}
	return KNXSayBusBoardOnly
}

// String is for test failures.
func (e KNXEntry) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s %s>%s %s=%s b_rx=%s b_tx=%s p_rx=%s p_tx=%s", e.ID, e.From, e.Src, e.Dst, e.APCI, e.Value, e.BRx, e.BTx, e.PRx, e.PTx)
	if e.Con != "" {
		b.WriteString(" con=" + e.Con)
	}
	if e.Ack != "" {
		b.WriteString(" ack=" + e.Ack)
	}
	if e.Reps > 0 {
		fmt.Fprintf(&b, " reps=%d", e.Reps)
	}
	b.WriteString(" say=" + e.Say)
	return b.String()
}
