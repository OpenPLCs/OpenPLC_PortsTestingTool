package ptlib

// The KNX analyser window (decision 151 #8, PORTTOOL-FLOW.md C.3.6 "KNX 分析",
// B.12): the board runs knx mode=frames ga=none, this PC's KNX USB interface
// sits on the same bus, and every telegram on the bus becomes one entry of
// what both sides made of it (knxlog.go, decision 260). Unlike the CAN
// window, a missing PC end leaves the board's half usable. Nothing is judged.

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"PortTool/src/knxusb"
	"PortTool/src/ptboard"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
)

// KNXPeer is this PC's end of the KNX bus (knxusb.Interface).
type KNXPeer interface {
	Send(knxusb.Telegram) error
	Events() <-chan knxusb.Event
	Name() string
	EMI() string
	Close() error
}

// KNXUnavailable says why the PC's end is not open. Why is one of the
// KNXWhy* codes; the page words them.
type KNXUnavailable struct{ Why, Detail string }

func (e KNXUnavailable) Error() string { return "KNX USB interface: " + e.Why + " " + e.Detail }

// Why the PC's end of the KNX window is closed.
const (
	KNXWhySim         = "sim"         // the simulated board has no KNX bus
	KNXWhyUnsupported = "unsupported" // no HID access on this system (not Windows, Linux or macOS)
	KNXWhyNone        = "none"        // no interface found
	KNXWhyPick        = "pick"        // several found, none picked in the connection block
	KNXWhyOpen        = "open"        // found, would not open or answer
	KNXWhyLost        = "lost"        // went away during the session
	KNXWhySecure      = "secure"      // a KNXnet/IP interface whose tunnelling needs KNX IP Secure (decision 221)
	KNXWhyBusy        = "busy"        // a KNXnet/IP interface with no free tunnel
)

// What the KNX window can do, beside LiveEnd. Side is CANBoard or CANPC.
const (
	LiveKNXSend   = "knx_send"   // Side writes Value to GA, every Every ms, Count times
	LiveKNXStop   = "knx_stop"   // stop Side's repeated send
	LiveKNXClear  = "knx_clear"  // forget the table and the counts
	LiveKNXReopen = "knx_reopen" // close the PC's interface and open the one picked now (decision 221)
	// LiveKNXUpdate changes Side's running repeat to the form's values (decision
	// 231): address, value, source, interval and length, without stopping it.
	LiveKNXUpdate = "knx_update"
)

const (
	knxMatchWait = 2 * time.Second
	knxRowsMax   = 500 // telegram entries kept
	knxBadMax    = 100 // bad frame entries kept to show; all are counted (decision 220)
	knxEveryMin  = 100 // ms; a telegram is about 20 ms on TP1 at 9600 bit/s
)

// KNXBoard is the board's side: the !knx frame's counters (B.12).
type KNXBoard struct {
	Bus      string `json:"bus"` // ok | dead | odd
	VCC      int    `json:"vcc"`
	Tx       int    `json:"tx"`
	Rx       int    `json:"rx"`
	CRCRaw   int    `json:"crc_raw"`
	CRCInv   int    `json:"crc_inv"`
	CRCBad   int    `json:"crc_bad"`
	Acks     int    `json:"acks"`
	AckOther int    `json:"ack_other"`
	Partial  int    `json:"partial"`
	Hidden   int    `json:"hidden"` // noise the board only counted, over its line budget (decision 261)
	BadChars int    `json:"bad_chars"`
	Pulses   int    `json:"pulses"`
	Dropped  int    `json:"dropped"`
	WAvg     int    `json:"w_avg"`
	DAvg     int    `json:"d_avg"`
	Quiet    int    `json:"quiet_ms"`
	PPS      int    `json:"pps"` // receive pulses per second over the last !knx period
	Every    int    `json:"every,omitempty"`
	Left     int    `json:"left,omitempty"`
}

// since is b's counters counted from base on; the state fields (bus, vcc,
// averages, quiet time, pulse rate, repeats) are b's own.
func (b KNXBoard) since(base KNXBoard) KNXBoard {
	b.Tx -= base.Tx
	b.Rx -= base.Rx
	b.CRCRaw -= base.CRCRaw
	b.CRCInv -= base.CRCInv
	b.CRCBad -= base.CRCBad
	b.Acks -= base.Acks
	b.AckOther -= base.AckOther
	b.Partial -= base.Partial
	b.Hidden -= base.Hidden
	b.BadChars -= base.BadChars
	b.Pulses -= base.Pulses
	b.Dropped -= base.Dropped
	return b
}

// under drops the base when the board's counters went back below it (the
// board started its counts again), so nothing reads negative.
func (base KNXBoard) under(raw KNXBoard) KNXBoard {
	if raw.Tx < base.Tx || raw.Rx < base.Rx || raw.CRCRaw < base.CRCRaw || raw.CRCInv < base.CRCInv ||
		raw.CRCBad < base.CRCBad || raw.Acks < base.Acks || raw.AckOther < base.AckOther ||
		raw.Partial < base.Partial || raw.Hidden < base.Hidden || raw.BadChars < base.BadChars ||
		raw.Pulses < base.Pulses || raw.Dropped < base.Dropped {
		return KNXBoard{}
	}
	return base
}

// KNXPC is this PC's side.
type KNXPC struct {
	Open    bool   `json:"open"`
	Name    string `json:"name,omitempty"`
	EMI     string `json:"emi,omitempty"`
	Tx      int    `json:"tx"`
	Rx      int    `json:"rx"`
	ConOK   int    `json:"con_ok"`
	ConFail int    `json:"con_fail"`
	Why     string `json:"why,omitempty"` // KNXWhy* while not open
	Detail  string `json:"detail,omitempty"`
	Every   int    `json:"every,omitempty"`
	Left    int    `json:"left,omitempty"`
}

// KNXView is what the KNX window draws.
type KNXView struct {
	Board   KNXBoard `json:"board"`
	PC      KNXPC    `json:"pc"`
	Matched int      `json:"matched"` // sends the other side received
	Missing int      `json:"missing"` // sends the other side did not receive within 2 s
	// Entries is the table (decision 260): one per telegram on the bus and
	// one per bad frame, oldest first; the page only draws them.
	Entries []KNXEntry `json:"entries"`
	Dropped int        `json:"dropped,omitempty"`
	// Decision 220: what the board heard, by kind. Good counts every telegram
	// that passed its check, BadTotal every bad frame (the table keeps the
	// last knxBadMax), AckTotal every acknowledge octet.
	Good     int `json:"good"`
	BadTotal int `json:"bad_total"`
	AckTotal int `json:"ack_total"`
	// Began is when the session started (Unix ms, this PC's clock): the window
	// shows each row's MS as a date and time (decision 230).
	Began int64 `json:"began"`
}

// knxKey is what two sides must agree on: destination and TPDU.
func knxKey(t knxusb.Telegram) (dst, body string) {
	return fmt.Sprintf("%v:%04X", t.Group, t.Dst), hex.EncodeToString(t.TPDU)
}

type knxRepeat struct {
	ga      uint16
	srcText string // board: the source address to set first, "" keeps the session's
	val     byte
	data    []byte // when set, sent after the APCI octet instead of val (DPT 9)
	toggle  bool   // val alternates 1 / 0 from one send to the next
	every   time.Duration
	left    int
	done    int // sent so far, the first included
	next    time.Time
}

// ParseKNXValue reads the window's value of type typ (LiveReq.Type): the
// 6-bit value, or the data octets of a DPT 9 value, and whether it alternates.
func ParseKNXValue(typ, value string) (val byte, data []byte, toggle bool, err error) {
	v := strings.TrimSpace(value)
	switch typ {
	case "", "num":
		n, e := strconv.Atoi(v)
		if e != nil || n < 0 || n > 63 {
			return 0, nil, false, SendFieldError{Field: "value"}
		}
		return byte(n), nil, false, nil
	case "sw":
		switch v {
		case "0", "1":
			return v[0] - '0', nil, false, nil
		case "t":
			return 1, nil, true, nil
		}
		return 0, nil, false, SendFieldError{Field: "value"}
	case "temp":
		f, e := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
		if e != nil {
			return 0, nil, false, SendFieldError{Field: "value"}
		}
		d, ok := knxusb.EncodeDPT9(f)
		if !ok {
			return 0, nil, false, SendFieldError{Field: "value"}
		}
		return 0, d[:], false, nil
	}
	return 0, nil, false, SendFieldError{Field: "type"}
}

// knxBadWhy says why a run of octets is no telegram.
func knxBadWhy(b []byte) string {
	switch {
	case len(b) >= 16:
		return "long"
	case len(b) >= 7 && 8+int(b[5]&0x0F) == len(b):
		return "crc"
	}
	return "short"
}

// ParseKNXSend reads the window's group address and value (0-63).
func ParseKNXSend(ga, value string) (uint16, byte, error) {
	a, err := knxusb.ParseGA(ga)
	if err != nil {
		return 0, 0, SendFieldError{Field: "ga"}
	}
	v, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || v < 0 || v > 63 {
		return 0, 0, SendFieldError{Field: "value"}
	}
	return a, byte(v), nil
}

// boardTelegram reads a !knx.tx / !knx.rx event: the octets that passed
// their check, decoded here rather than trusting the board's own unpacking.
func boardTelegram(f ptproto.Frame) (knxusb.Telegram, string, bool) {
	t, raw, _, ok := boardTelegramRep(f)
	return t, raw, ok
}

// boardTelegramRep is boardTelegram plus the control octet's repeat flag
// (bit 5 clear: the sender sent it again for want of an acknowledge).
func boardTelegramRep(f ptproto.Frame) (knxusb.Telegram, string, bool, bool) {
	raw := get(f, "raw")
	b, err := hex.DecodeString(strings.ReplaceAll(raw, ".", ""))
	if err != nil {
		return knxusb.Telegram{}, raw, false, false
	}
	if get(f, "crc") == "inv" {
		for i := range b {
			b[i] = ^b[i]
		}
	}
	t, err := knxusb.ParseTP1(b)
	return t, raw, len(b) > 0 && b[0]&0x20 == 0, err == nil
}

// boardOctets is the !knx.rx event's octets as received.
func boardOctets(f ptproto.Frame) []byte {
	b, _ := hex.DecodeString(strings.ReplaceAll(get(f, "raw"), ".", ""))
	return b
}

func (e *Engine) runKNXWin(ctx context.Context, j *job) (ptreport.Outcome, string, string) {
	if e.NoLive {
		return ptreport.OutcomeSkipped, ReasonLiveFull, ""
	}
	att := ptreport.Attempt{N: 1, StartedAt: time.Now()}
	send := func(cmd string) error {
		att.Sent = append(att.Sent, cmd)
		lines, err := e.Board.Send(cmd, ptboard.ExpectOne, ptboard.DefaultTimeout)
		att.Raw = append(att.Raw, lines...)
		return err
	}
	events, unsub := e.Board.Subscribe(512)
	defer unsub()
	if err := send("pt.start knx mode=frames ga=none period=500"); err != nil {
		_ = send("pt.stop knx")
		o, d := e.recordErr(j, att, err)
		return o, "", d
	}

	v := KNXView{Entries: []KNXEntry{}}
	var peer KNXPeer
	// openPeer opens this PC's end; the board's half never waits for it.
	openPeer := func() {
		v.PC = KNXPC{}
		if e.KNX == nil {
			v.PC.Why = KNXWhyNone
		} else if p, err := e.KNX(); err != nil {
			var why KNXUnavailable
			if errors.As(err, &why) {
				v.PC.Why, v.PC.Detail = why.Why, why.Detail
			} else {
				v.PC.Why, v.PC.Detail = KNXWhyOpen, err.Error()
			}
		} else {
			peer = p
			v.PC.Open, v.PC.Name, v.PC.EMI = true, p.Name(), p.EMI()
		}
	}
	openPeer()
	shut := func() {
		_ = send("pt.stop knx")
		if peer != nil {
			_ = peer.Close()
			peer = nil
		}
	}

	reqs := make(chan liveMsg)
	e.mu.Lock()
	if e.lives == nil {
		e.lives = map[string]chan liveMsg{}
	}
	e.lives[j.item.ID] = reqs
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.lives, j.item.ID)
		e.mu.Unlock()
	}()

	// raw is the board's counters as it reports them (since the session
	// started); base is raw at the last 清除. The window shows raw - base, so
	// 清除 clears the board's half too, the inverted-check notice included
	// (user 2026-12-16).
	var raw, base KNXBoard
	began := time.Now()
	v.Began = began.UnixMilli()
	log := newKNXLog(began)
	rep := map[string]*knxRepeat{}

	show := func() {
		c := v
		c.Entries = log.entries()
		c.Matched, c.Missing, c.Dropped = log.matched, log.missing, log.dropped
		c.Board.Every, c.Board.Left, c.PC.Every, c.PC.Left = 0, 0, 0, 0
		if r := rep[CANBoard]; r != nil {
			c.Board.Every, c.Board.Left = int(r.every/time.Millisecond), r.left
		}
		if r := rep[CANPC]; r != nil {
			c.PC.Every, c.PC.Left = int(r.every/time.Millisecond), r.left
		}
		e.change(j.item.ID, func(s *State) { s.Live = &LiveState{Kind: "knx", KNX: &c} })
	}
	sendFrom := func(side string, r *knxRepeat) error {
		if side == CANPC {
			if peer == nil {
				return errors.New("this PC's KNX USB interface is not open")
			}
			t := knxusb.GroupWrite(0, r.ga, r.val)
			if r.data != nil {
				t = knxusb.GroupWriteData(0, r.ga, r.data)
			}
			err := peer.Send(t)
			if err == nil {
				v.PC.Tx++
			}
			log.pcTx(time.Now(), t, err == nil)
			return err
		}
		val := strconv.Itoa(int(r.val))
		if r.data != nil {
			val = "x" + strings.ToUpper(hex.EncodeToString(r.data))
		}
		cmd := fmt.Sprintf("pt.set knx tx=%s:%s", knxusb.GAText(r.ga), val)
		if r.srcText != "" {
			cmd = fmt.Sprintf("pt.set knx src=%s tx=%s:%s", r.srcText, knxusb.GAText(r.ga), val)
		}
		// The board reports the telegram itself as !knx.tx; the entry comes from that.
		return send(cmd)
	}
	end := func(o ptreport.Outcome) (ptreport.Outcome, string, string) {
		// Nothing can come in any more: what is still awaited did not come, so
		// the table left standing shows no 等待.
		log.settle(time.Now().Add(knxMatchWait), peer != nil)
		shut()
		att.Outcome = o
		att.DurationMS = time.Since(att.StartedAt).Milliseconds()
		att.SetExtra("knx_matched", strconv.Itoa(log.matched))
		att.SetExtra("knx_missing", strconv.Itoa(log.missing))
		att.SetExtra("knx_crc_bad", strconv.Itoa(v.Board.CRCBad))
		if v.PC.Name != "" {
			att.SetExtra("knx_interface", v.PC.Name+" "+v.PC.EMI)
		}
		e.addAttempts(j, att)
		show()
		return o, "", ""
	}

	// onReq is one action from the window; true when it ends the session.
	onReq := func(m liveMsg) bool {
		r := m.req
		switch r.Op {
		case LiveEnd:
			m.reply <- nil
			return true
		case LiveKNXSend, LiveKNXUpdate:
			ga, err := knxusb.ParseGA(r.GA)
			if err != nil {
				err = SendFieldError{Field: "ga"}
			}
			var val byte
			var data []byte
			var toggle bool
			if err == nil {
				val, data, toggle, err = ParseKNXValue(r.Type, r.Value)
			}
			var src uint16
			if err == nil && r.Side == CANBoard && strings.TrimSpace(r.Src) != "" {
				if src, err = knxusb.ParseIA(r.Src); err != nil {
					err = SendFieldError{Field: "src"}
				}
			}
			if err == nil && r.Side != CANBoard && r.Side != CANPC {
				err = errors.New("no such side " + r.Side)
			}
			if err == nil {
				err = checkRepeat(r.Every, r.Count, knxEveryMin)
			}
			if err != nil {
				m.reply <- err
				return false
			}
			x := &knxRepeat{ga: ga, val: val, data: data, toggle: toggle}
			if r.Side == CANBoard && strings.TrimSpace(r.Src) != "" {
				x.srcText = knxusb.IAText(src)
			}
			if r.Op == LiveKNXUpdate {
				// The running repeat takes the new values from its next send on.
				if cur := rep[r.Side]; cur != nil {
					if !(toggle && cur.toggle) {
						cur.val = val
					}
					cur.ga, cur.data, cur.toggle, cur.srcText = ga, data, toggle, x.srcText
					if every := time.Duration(r.Every) * time.Millisecond; every > 0 && every != cur.every {
						cur.every = every
						if n := time.Now().Add(every); n.Before(cur.next) {
							cur.next = n
						}
					}
					if cur.left = r.Count - cur.done; cur.left <= 0 {
						delete(rep, r.Side)
					}
				}
				show()
				m.reply <- nil
				return false
			}
			delete(rep, r.Side)
			err = sendFrom(r.Side, x)
			if err == nil && r.Every > 0 && r.Count > 1 {
				x.every = time.Duration(r.Every) * time.Millisecond
				x.left, x.done, x.next = r.Count-1, 1, time.Now().Add(x.every)
				rep[r.Side] = x
			}
			show()
			m.reply <- err
		case LiveKNXStop:
			delete(rep, r.Side)
			show()
			m.reply <- nil
		case LiveKNXReopen:
			delete(rep, CANPC)
			if peer != nil {
				_ = peer.Close()
				peer = nil
			}
			openPeer()
			show()
			m.reply <- nil
		case LiveKNXClear:
			pc := v.PC
			pc.Tx, pc.Rx, pc.ConOK, pc.ConFail = 0, 0, 0, 0
			base = raw
			v = KNXView{Board: raw.since(base), PC: pc, Entries: []KNXEntry{}, Began: v.Began}
			log.clear()
			show()
			m.reply <- nil
		default:
			m.reply <- errors.New("unknown action " + r.Op)
		}
		return false
	}

	// The previous !knx frame's board time and pulse count, for PPS.
	var lastT, lastPulses int
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	show()
	for {
		// The window's actions go first: on a busy bus every frame is an
		// event, and a press of 发送 / 停止连发 that waits behind them past
		// Live's 2 s is refused while the repeat goes on (user 2026-12-16:
		// 「连续发送点发送，按钮没有变成停止发送」).
		select {
		case m := <-reqs:
			if onReq(m) {
				return end(Recorded)
			}
			continue
		default:
		}
		var pcEvents <-chan knxusb.Event
		if peer != nil {
			pcEvents = peer.Events()
		}
		select {
		case <-ctx.Done():
			return end(ptreport.OutcomeStopped)
		case ev, ok := <-events:
			if !ok {
				shut()
				o, d := e.recordErr(j, att, errors.New("the board stopped answering"))
				return o, "", d
			}
			if ev.Kind != ptproto.LineFrame {
				continue
			}
			f := ev.Frame
			switch f.Port {
			case "knx.tx":
				t, raw, ok := boardTelegram(f)
				log.boardTx(time.Now(), t, raw, ok, peer != nil)
			case "knx.rx":
				if get(f, "n") == "1" {
					// An acknowledge octet: crc= names its kind. It answers
					// the telegram the board reported just before it.
					v.AckTotal++
					log.ack(get(f, "crc"))
					break
				}
				t, raw, rep, ok := boardTelegramRep(f)
				if !ok || get(f, "crc") == "bad" {
					v.BadTotal++
					log.bad(time.Now(), boardOctets(f), raw)
					break
				}
				v.Good++
				log.boardRx(time.Now(), t, raw, rep, get(f, "crc") == "inv", peer != nil)
			case "knx.sum":
				// mode=frames sends its frame-layer counters on their own line:
				// together with the bit-engine statistics on !knx they overran
				// PORTTOOL_REPLY_MAX (fixture TODO #137). Disjoint fields, so the
				// two lines simply both land in Board.
				b := &raw
				num := func(k string) int { n, _ := strconv.Atoi(get(f, k)); return n }
				b.Tx, b.Rx = num("tx_frames"), num("rx_frames")
				b.CRCRaw, b.CRCInv, b.CRCBad = num("crc_raw"), num("crc_inv"), num("crc_bad")
				b.Acks, b.AckOther, b.Partial = num("acks"), num("ack_other"), num("partial")
				b.Hidden = num("hidden")
				base = base.under(raw)
				v.Board = raw.since(base)
				b = &v.Board
				// Fixture 0.19.3 gives noise a line budget (decision 261): the
				// totals come from the board's counters, the lines are a sample.
				if b.CRCBad > v.BadTotal {
					v.BadTotal = b.CRCBad
				}
				if n := b.Acks + b.AckOther; n > v.AckTotal {
					v.AckTotal = n
				}
			case "knx":
				b := &raw
				b.Bus = get(f, "bus")
				num := func(k string) int { n, _ := strconv.Atoi(get(f, k)); return n }
				b.VCC = num("vcc")
				b.BadChars, b.Pulses, b.Dropped = num("bad"), num("pulses"), num("dropped")
				b.WAvg, b.DAvg = num("w_avg"), num("d_avg")
				b.Quiet = num("quiet_ms")
				// Pulses per second over at least 5 s of the board's own clock (t=
				// is the frame's Tick): a 500 ms period between two telegrams
				// read 0 and the next one a burst (user 2026-12-09).
				t := int(f.Tick)
				switch {
				case lastT == 0 || t < lastT || b.Pulses < lastPulses:
					lastT, lastPulses = t, b.Pulses
				case t-lastT >= 5000:
					b.PPS = (b.Pulses - lastPulses) * 1000 / (t - lastT)
					lastT, lastPulses = t, b.Pulses
				}
				base = base.under(raw)
				v.Board = raw.since(base)
			default:
				continue
			}
			show()
		case pe, ok := <-pcEvents:
			if !ok {
				// The board's half stays usable.
				_ = peer.Close()
				peer = nil
				v.PC.Open, v.PC.Why = false, KNXWhyLost
				delete(rep, CANPC)
				show()
				continue
			}
			if pe.Kind == knxusb.KindCon {
				// The confirmation settles the oldest unconfirmed send it describes.
				if log.con(pe.T, pe.OK) {
					if pe.OK {
						v.PC.ConOK++
					} else {
						v.PC.ConFail++
					}
				}
			} else {
				v.PC.Rx++
				log.pcRx(time.Now(), pe.T, pe.Rep)
			}
			show()
		case now := <-tick.C:
			changed := log.settle(now, peer != nil)
			for side, r := range rep {
				if now.Before(r.next) {
					continue
				}
				if r.toggle {
					r.val ^= 1
				}
				_ = sendFrom(side, r)
				r.left--
				r.done++
				r.next = now.Add(r.every)
				if r.left <= 0 {
					delete(rep, side)
				}
				changed = true
			}
			if changed {
				show()
			}
		case m := <-reqs:
			if onReq(m) {
				return end(Recorded)
			}
		}
	}
}
