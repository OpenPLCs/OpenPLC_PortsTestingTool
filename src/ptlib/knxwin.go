package ptlib

// The KNX analyser window (decision 151 #8, PORTTOOL-FLOW.md C.3.6 "KNX 分析",
// B.12): the board runs knx mode=frames ga=none, this PC's KNX USB interface
// sits on the same bus, and every telegram either side sends is matched
// against what the other side receives. Unlike the CAN window, a missing PC
// end leaves the board's half usable. Nothing is judged.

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
	knxRowsMax   = 500
	knxBadMax    = 40  // bad frames kept to show; all are counted (decision 220)
	knxAckMax    = 200 // acknowledge octets kept to show
	knxEveryMin  = 100 // ms; a telegram is about 20 ms on TP1 at 9600 bit/s
)

// KNXRow is one telegram one side sent or received.
type KNXRow struct {
	MS    int64  `json:"ms"`
	Side  string `json:"side"` // board | pc
	Dir   string `json:"dir"`  // tx | rx
	Src   string `json:"src,omitempty"`
	Dst   string `json:"dst,omitempty"`
	APCI  string `json:"apci,omitempty"` // write | read | response | ""
	Value string `json:"value,omitempty"`
	Long  bool   `json:"long,omitempty"`  // Value is data octets in hex, not the 6-bit value
	Rep   bool   `json:"rep,omitempty"`   // board rx: the sender's repeat of an unacknowledged telegram
	Heard bool   `json:"heard,omitempty"` // board tx: the board read its own telegram back
	Raw   string `json:"raw,omitempty"`   // board: the octets as reported
	CRC   string `json:"crc,omitempty"`   // board rx: raw | inv | bad
	Match string `json:"match,omitempty"` // tx: wait | ok | bad | missing | unsent; rx: ok | self
	Got   string `json:"got,omitempty"`
	Con   string `json:"con,omitempty"` // pc tx: ok | fail, the interface's L_Data.con
}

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

// KNXBad is one run of octets the board could not make a telegram of.
type KNXBad struct {
	MS  int64  `json:"ms"`
	N   int    `json:"n"`
	Raw string `json:"raw"`
	Why string `json:"why"` // long: 16 octets and still no telegram | crc: length right, check wrong | short: cut off
}

// KNXAck is one acknowledge octet the board heard.
type KNXAck struct {
	MS   int64  `json:"ms"`
	Kind string `json:"kind"` // ack | nak | busy | bad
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
	Matched int      `json:"matched"`
	Missing int      `json:"missing"`
	Bad     int      `json:"bad"`
	Rows    []KNXRow `json:"rows"`
	Dropped int      `json:"dropped,omitempty"`
	// Decision 220: what the board heard, by kind. Good counts every telegram
	// that passed its check; bad frames and acknowledges keep only the last few.
	Good     int      `json:"good"`
	Bads     []KNXBad `json:"bads"`
	BadTotal int      `json:"bad_total"`
	Acks     []KNXAck `json:"acks"`
	AckTotal int      `json:"ack_total"`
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

	v := KNXView{Rows: []KNXRow{}, Bads: []KNXBad{}, Acks: []KNXAck{}}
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

	began := time.Now()
	v.Began = began.UnixMilli()
	// The board hears its own telegram on the same pair; those rows are marked, not matched.
	match := frameMatcher{wait: knxMatchWait}
	rep := map[string]*knxRepeat{}

	show := func() {
		c := v
		c.Rows = append([]KNXRow(nil), v.Rows...)
		c.Bads = append([]KNXBad(nil), v.Bads...)
		c.Acks = append([]KNXAck(nil), v.Acks...)
		c.Board.Every, c.Board.Left, c.PC.Every, c.PC.Left = 0, 0, 0, 0
		if r := rep[CANBoard]; r != nil {
			c.Board.Every, c.Board.Left = int(r.every/time.Millisecond), r.left
		}
		if r := rep[CANPC]; r != nil {
			c.PC.Every, c.PC.Left = int(r.every/time.Millisecond), r.left
		}
		e.change(j.item.ID, func(s *State) { s.Live = &LiveState{Kind: "knx", KNX: &c} })
	}
	add := func(r KNXRow) int {
		r.MS = time.Since(began).Milliseconds()
		v.Rows = append(v.Rows, r)
		if over := len(v.Rows) - knxRowsMax; over > 0 {
			v.Rows = v.Rows[over:]
			v.Dropped += over
			match.dropped(over)
		}
		return len(v.Rows) - 1
	}
	rowOf := func(side, dir string, t knxusb.Telegram) KNXRow {
		return KNXRow{Side: side, Dir: dir, Src: knxusb.IAText(t.Src), Dst: t.DstText(), APCI: t.APCI(), Value: t.Value(),
			Long: len(t.TPDU) > 2}
	}
	sent := func(side string, t knxusb.Telegram, r KNXRow, ok bool) {
		r.Match = "wait"
		if !ok {
			r.Match = "unsent"
		}
		if ok && peer == nil {
			r.Match = "" // nobody on the other side to wait for
		}
		i := add(r)
		dst, tp := knxKey(t)
		if side == CANBoard && ok {
			match.sentOwn(i, dst, tp, t.Src)
		}
		if r.Match != "wait" {
			return
		}
		if o, ok := match.sent(i, side, dst, tp); ok {
			v.Rows[i].Match, v.Rows[o].Match = "ok", "ok"
			v.Matched++
		}
	}
	received := func(side string, t knxusb.Telegram, r KNXRow) {
		dst, tp := knxKey(t)
		if side == CANBoard && match.heardOwn(dst, tp, t.Src) {
			r.Match = "self"
			// The latest of the board's own sends this answers.
			for k := len(v.Rows) - 1; k >= 0; k-- {
				x := &v.Rows[k]
				if x.Side == CANBoard && x.Dir == "tx" && !x.Heard && x.Dst == r.Dst && x.Value == r.Value {
					x.Heard = true
					break
				}
			}
			add(r)
			return
		}
		i := add(r)
		if p, ok := match.received(i, side, dst, tp, r.Value); ok {
			v.Rows[p].Match, v.Rows[i].Match = "ok", "ok"
			v.Matched++
		}
	}
	expire := func(now time.Time) {
		for _, x := range match.expire(now) {
			if x.got != "" {
				v.Rows[x.row].Match, v.Rows[x.row].Got = "bad", x.got
				v.Bad++
			} else {
				v.Rows[x.row].Match = "missing"
				v.Missing++
			}
		}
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
			row := rowOf(CANPC, "tx", t)
			row.Src = "" // the interface puts its own address in
			sent(CANPC, t, row, err == nil)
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
		// The board reports the telegram itself as !knx.tx; the row comes from that.
		return send(cmd)
	}
	end := func(o ptreport.Outcome) (ptreport.Outcome, string, string) {
		shut()
		att.Outcome = o
		att.DurationMS = time.Since(att.StartedAt).Milliseconds()
		att.SetExtra("knx_matched", strconv.Itoa(v.Matched))
		att.SetExtra("knx_missing", strconv.Itoa(v.Missing))
		att.SetExtra("knx_bad", strconv.Itoa(v.Bad))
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
			v = KNXView{Board: v.Board, PC: pc, Rows: []KNXRow{}, Bads: []KNXBad{}, Acks: []KNXAck{}, Began: v.Began}
			match.clear()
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
				r := KNXRow{Side: CANBoard, Dir: "tx", Raw: raw}
				if ok {
					r = rowOf(CANBoard, "tx", t)
					r.Raw = raw
				}
				sent(CANBoard, t, r, ok)
			case "knx.rx":
				ms := time.Since(began).Milliseconds()
				if get(f, "n") == "1" {
					// An acknowledge octet: crc= names its kind.
					v.AckTotal++
					v.Acks = append(v.Acks, KNXAck{MS: ms, Kind: get(f, "crc")})
					if over := len(v.Acks) - knxAckMax; over > 0 {
						v.Acks = v.Acks[over:]
					}
					break
				}
				t, raw, rep, ok := boardTelegramRep(f)
				if !ok || get(f, "crc") == "bad" {
					b := boardOctets(f)
					v.BadTotal++
					v.Bads = append(v.Bads, KNXBad{MS: ms, N: len(b), Raw: raw, Why: knxBadWhy(b)})
					if over := len(v.Bads) - knxBadMax; over > 0 {
						v.Bads = v.Bads[over:]
					}
					break
				}
				v.Good++
				r := rowOf(CANBoard, "rx", t)
				r.Raw, r.CRC, r.Rep = raw, get(f, "crc"), rep
				received(CANBoard, t, r)
			case "knx.sum":
				// mode=frames sends its frame-layer counters on their own line:
				// together with the bit-engine statistics on !knx they overran
				// PORTTOOL_REPLY_MAX (fixture TODO #137). Disjoint fields, so the
				// two lines simply both land in Board.
				b := &v.Board
				num := func(k string) int { n, _ := strconv.Atoi(get(f, k)); return n }
				b.Tx, b.Rx = num("tx_frames"), num("rx_frames")
				b.CRCRaw, b.CRCInv, b.CRCBad = num("crc_raw"), num("crc_inv"), num("crc_bad")
				b.Acks, b.AckOther, b.Partial = num("acks"), num("ack_other"), num("partial")
			case "knx":
				b := &v.Board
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
				for i := range v.Rows {
					r := &v.Rows[i]
					if r.Side != CANPC || r.Dir != "tx" || r.Con != "" || r.Match == "unsent" ||
						r.Dst != pe.T.DstText() || r.APCI != pe.T.APCI() || r.Value != pe.T.Value() {
						continue
					}
					r.Con = "fail"
					v.PC.ConFail++
					if pe.OK {
						r.Con = "ok"
						v.PC.ConOK++
						v.PC.ConFail--
					}
					break
				}
			} else {
				v.PC.Rx++
				received(CANPC, pe.T, rowOf(CANPC, "rx", pe.T))
			}
			show()
		case now := <-tick.C:
			changed := match.waiting()
			expire(now)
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
