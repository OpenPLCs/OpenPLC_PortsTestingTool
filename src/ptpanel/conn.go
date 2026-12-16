package ptpanel

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptproto"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

// The connection block at the top left: the board's clock under the control
// port, the reference board as a second board connection, and whether an
// ST-Link is plugged in. $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.6, "连接区".

type connState struct {
	mu      sync.Mutex
	clock   boardClock
	reading bool
	ref     refConn
	probe   probeState
	bor     borState  // automatic BOR set on the registered probe's board, stbor.go
	knx     knxState  // the KNX interface row, knxusb.go
	reid    reidState // the control port's periodic pt.id, reid.go (decision 223)
	// answered: when the control port last answered (rtc.read or pt.id), so a
	// board that went quiet shows as not answering, not as the last reading (decision 224).
	answered      time.Time
	answeredBoard *ptboard.Board
	// uidAsked: the connection whose UID usbserial.go asked for, so a board
	// that does not answer pt.id is not asked every second.
	uidAsked *ptboard.Board
	// hang: the registered ST-Link's look at a board whose control port went
	// silent (hangcheck.go, decision 262); hangSaid: the last word logged.
	hang     hangState
	hangSaid string
}

type boardClock struct {
	board *ptboard.Board // the connection this reading came from
	Date  string         `json:"date"`
	Time  string         `json:"time"`
	Init  bool           `json:"init"` // false: nobody ever set the calendar
	Clk   string         `json:"clk"`
	At    time.Time      `json:"-"`
	Err   msg            `json:"error"`
}

type refConn struct {
	board    *ptboard.Board
	port     string
	firmware string
	uid      string // pt.id, for the group heading and its USB serial (decision 163)
	err      msg
}

type probeState struct {
	at      time.Time // when the list was last read
	checked bool
	busy    bool
	cli     bool
	probes  []stlink.Probe
	err     msg
}

// borState records automatic BOR handling for the registered probe's board:
// which boards have been handled (by chip UID, so it happens once), and whether
// the last attempt failed and why (for the connection zone's short word). stbor.go.
type borState struct {
	handled map[string]bool
	failed  bool
	uid     string
	reason  msg
}

// clockEvery is how often the board's time may be asked for; the page polls
// once a second, and a second tab polling too must not double the traffic.
const clockEvery = 900 * time.Millisecond

// clockTimeout keeps one poll from holding the command line for long; the
// board answers rtc.read at once.
const clockTimeout = time.Second

func (s *Server) connRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/conn", s.handleConn)
	mux.HandleFunc("/api/ref", s.handleRef)
	mux.HandleFunc("/api/knxusb", s.handleKNXUSB)
	mux.HandleFunc("/api/stlink/blink", s.handleStlinkBlink)
	mux.HandleFunc("/api/stlink/swd", s.handleStlinkSWD)
}

// handleStlinkSWD is one ST-Link's SWD clock for flashing, recorded by its
// serial number (src/stlink freq.go): GET ?sn= reads it ("recorded" false: no
// record, the default applies), POST {"sn","khz"} records it. There is no
// clock for all probes (user 2026-12-12).
func (s *Server) handleStlinkSWD(w http.ResponseWriter, r *http.Request) {
	sn := r.URL.Query().Get("sn")
	if r.Method == http.MethodPost {
		var body struct {
			SN  string `json:"sn"`
			KHz int    `json:"khz"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SN == "" || !stlink.ValidKHz(body.KHz) {
			writeErr(w, 400, m("go.settings.bad_request"))
			return
		}
		if err := stlink.SetKHz(body.SN, body.KHz); err != nil {
			writeJSON(w, 200, map[string]any{"error": m("go.settings.not_saved", "detail", err)})
			return
		}
		sn = body.SN
	}
	khz, recorded := stlink.KHzFor(sn)
	writeJSON(w, 200, map[string]any{"sn": sn, "khz": khz, "recorded": recorded, "default": stlink.DefaultKHz, "choices": stlink.SWDFreqChoices})
}

// handleStlinkBlink blinks the board's LED3 (PE2, green) behind one probe for a
// few seconds so a person can tell two identical probes apart by which board's
// green light blinks (decision 218; the old COM-LED method did not blink). The
// test instance refuses it like other real hardware (stlinkusb.RefuseReal). It
// runs for the whole blink, so the page disables its button until the reply
// comes back.
func (s *Server) handleStlinkBlink(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SN      string `json:"sn"`
		Seconds int    `json:"seconds"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.SN == "" {
		writeErr(w, 400, m("go.conn.stlink_blink_nosn"))
		return
	}
	if body.Seconds == 0 {
		body.Seconds = 8
	}
	lg, err := stlinkusb.Blink(body.SN, body.Seconds)
	if err != nil {
		writeJSON(w, 200, map[string]any{"error": m("go.conn.stlink_blink_failed", "detail", err.Error())})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "toggles": lg.Toggles})
}

// probeEvery is how stale the ST-Link list may get: 3 s, whatever it showed
// last, so an ST-Link pulled out or a board switched off shows within seconds
// (decision 224; it was 20 s once the registered probe read fine). Listing with
// our own USB code takes milliseconds. Called with s.conn.mu held.
func (s *Server) probeEvery() time.Duration { return 3 * time.Second }

// handleConn answers the page's once-a-second poll. POST {"stlink": true}
// looks for ST-Links again before answering; {"ip": true} looks for the
// board's address again (the 网口 row's 重试, decision 170).
func (s *Server) handleConn(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Stlink bool `json:"stlink"`
			IP     bool `json:"ip"`
			Ctl    bool `json:"ctl"` // 重新检测: ask the control port who it is now (decision 224)
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Stlink {
			s.probeStlink()
		}
		if body.Ctl {
			s.mu.Lock()
			b := s.board
			s.mu.Unlock()
			if b != nil && s.libIdle() {
				s.reidentify(b)
			}
		}
		if body.IP {
			s.retryIPProbe()
		}
	} else {
		s.conn.mu.Lock()
		first := !s.conn.probe.checked && !s.conn.probe.busy
		again := s.conn.probe.checked && !s.conn.probe.busy && time.Since(s.conn.probe.at) > s.probeEvery()
		s.conn.mu.Unlock()
		// The simulated board chosen as the board: no real probe is looked
		// for unless asked (POST stlink, the registration's ST-Link list).
		if (first || again) && !s.simBoard.Load() {
			// Listing probes takes a second or two; the first poll starts it
			// and later polls pick the answer up.
			go s.probeStlink()
		}
	}
	s.readClock()
	s.recheckBoard()
	s.maybeCheckHang()
	out := s.connJSON()
	// The peer rows' counts, refreshed with the clock (PORTTOOL-FLOW.md C.3.6 "连接区").
	s.mu.Lock()
	out["links"] = s.linksLocked()
	out["boardIP"] = s.ipJSON()
	// R&D connects by itself (line.go rdAttach); the page follows this.
	out["connected"] = s.board != nil
	s.mu.Unlock()
	out["match"] = s.matchJSON()
	out["usb"] = s.usbJSON()
	// 「连着电脑的板子」 by UID (decision 264).
	out["seen"] = s.seenJSON()
	// The cached ST-Link detection for R&D step 2 (decision 219); nil when no
	// probe is registered. detectJSON copies the cache under its own lock.
	out["detect"] = s.detectJSON()
	writeJSON(w, 200, out)
}

// readClock asks the board for its time, unless it was asked a moment ago or
// a command is on the line: skipped, not queued, so a poll never delays a command.
func (s *Server) readClock() {
	s.mu.Lock()
	b := s.board
	s.mu.Unlock()

	c := &s.conn
	c.mu.Lock()
	if b == nil {
		c.clock = boardClock{}
		c.mu.Unlock()
		return
	}
	if c.reading || (c.clock.board == b && time.Since(c.clock.At) < clockEvery) {
		c.mu.Unlock()
		return
	}
	c.reading = true
	c.mu.Unlock()

	lines, sent, err := b.TrySend("pt.run rtc.read", ptboard.ExpectOne, clockTimeout)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.reading = false
	if !sent {
		return
	}
	next := boardClock{board: b, At: time.Now()}
	if err != nil {
		next.Err = msgOf(err)
	} else {
		c.answered, c.answeredBoard = time.Now(), b
		next.Date, next.Time, next.Init, next.Clk = parseClock(lines)
		if next.Time == "" {
			next.Err = m("go.conn.clock_unreadable")
		}
	}
	c.clock = next
}

// parseClock reads "OK rtc.read init=1 clk=lse date=26-09-07 time=13:45:07".
func parseClock(lines []string) (date, clock string, init bool, clk string) {
	for _, l := range lines {
		kind, body := ptproto.Classify(l)
		if kind != ptproto.LineOK {
			continue
		}
		f := ptproto.Fields(body)
		d, _ := ptproto.Get(f, "date")
		t, _ := ptproto.Get(f, "time")
		i, _ := ptproto.Get(f, "init")
		k, _ := ptproto.Get(f, "clk")
		if d != "" && len(d) == 8 {
			d = "20" + d // the RTC keeps a two-digit year
		}
		return d, t, i == "1", k
	}
	return "", "", false, ""
}

func (s *Server) connJSON() map[string]any {
	// Compute the guard before taking c.mu: stlinkGuard locks c.mu itself.
	mismatch, stUID, ctlUID := s.stlinkGuard()
	s.mu.Lock()
	b, fw, uid, knxTx := s.board, s.caps.Version, s.uid, s.knxTx
	s.mu.Unlock()
	c := &s.conn
	c.mu.Lock()
	defer c.mu.Unlock()
	// How long the control port has been silent: -1 before its first answer
	// on this connection (decision 224).
	quiet := int64(-1)
	if b != nil && c.answeredBoard == b {
		quiet = time.Since(c.answered).Milliseconds()
	}
	// How long since the board sent any line: frames still flowing while
	// commands go unanswered mean a starved command loop, not a dead board
	// (decision 261). -1 before the first line.
	heard := int64(-1)
	if b != nil {
		if at := b.Heard(); !at.IsZero() {
			heard = time.Since(at).Milliseconds()
		}
	}
	var clock any
	if c.clock.board != nil {
		clock = map[string]any{
			"date":   c.clock.Date,
			"time":   c.clock.Time,
			"init":   c.clock.Init,
			"clk":    c.clock.Clk,
			"age_ms": time.Since(c.clock.At).Milliseconds(),
			"error":  c.clock.Err,
		}
	}
	probes := c.probe.probes
	if probes == nil {
		probes = []stlink.Probe{}
	}
	return map[string]any{
		"firmware":     fw,
		"uid":          uid,
		"knx_tx":       knxTx,
		"ctl_quiet_ms": quiet,
		"ctl_heard_ms": heard,
		"hang":         c.hangJSONLocked(b),
		"clock":        clock,
		"ref":          c.refJSONLocked(),
		"stlink": map[string]any{
			"checked": c.probe.checked,
			"busy":    c.probe.busy,
			"cli":     c.probe.cli,
			"probes":  probes,
			"error":   c.probe.err,
			"guard": map[string]any{
				"mismatch": mismatch,
				"st_uid":   stUID,
				"ctl_uid":  ctlUID,
			},
			"bor": map[string]any{
				"failed": c.bor.failed,
				"word":   m("go.stflow.bor_not_set"),
				"why":    c.bor.reason,
			},
		},
	}
}

func (s *Server) probeStlink() {
	c := &s.conn
	c.mu.Lock()
	if c.probe.busy {
		c.mu.Unlock()
		return
	}
	c.probe.busy = true
	c.mu.Unlock()

	probes, err := listProbes()

	c.mu.Lock()
	c.probe = probeState{at: time.Now(), checked: true, cli: !stlink.ErrNotFound(err), probes: probes}
	switch {
	case stlink.ErrNotFound(err):
		c.probe.err = m("go.conn.stlink_no_cli")
	case err != nil:
		c.probe.err = m("go.conn.stlink_failed", "detail", err.Error())
	}
	c.mu.Unlock()
	for _, p := range probes {
		rememberBoard(p.Target, seenOnSTLink)
	}

	// When a powered board is behind the registered ST-Link, set its BOR level
	// automatically the first time it appears (once per board, decision 218).
	s.mu.Lock()
	sn := s.STLinkSN
	s.mu.Unlock()
	if sn != "" {
		for _, p := range probes {
			if p.SN == sn && p.Powered && p.Target != "" {
				s.ensureBORForProbe(sn, p.Target)
				break
			}
		}
	}
}

// listProbes lists the ST-Links. It uses our own USB code (stlinkusb): fast
// (milliseconds), reads each probe's voltage and, when powered, the chip UID
// without resetting the board. Where that backend is unsupported (macOS) it
// falls back to STM32_Programmer_CLI, which reads the UID the slow way
// (decision 218, PORTTOOL-FLOW.md C.3.5).
// usbList lists the probes over our own USB code; tests replace it so they never
// touch a real ST-Link plugged into the test machine.
var usbList = stlinkusb.List

func listProbes() ([]stlink.Probe, error) {
	// The test instance may stand in a fake probe source (decision 214) so the
	// browser tests can exercise the ST-Link-first flow without real hardware.
	if ps, ok := fakeProbeList(); ok {
		return ps, nil
	}
	if stlinkusb.Supported() {
		us, err := usbList()
		if err != nil {
			return nil, err
		}
		probes := make([]stlink.Probe, len(us))
		for i, u := range us {
			probes[i] = stlink.Probe{SN: u.SN, FW: u.FW, Board: "ST-Link", Target: u.Target,
				TargetErr: u.Err, Volts: u.Volts, Powered: u.Powered, NoAnswer: u.NoAnswer}
		}
		return probes, nil
	}
	// macOS: the CLI lists probes and reads each UID without a reset.
	probes, err := stlink.ListProbes()
	for i := range probes {
		if pr, oerr := stlink.OpenSN(probes[i].SN); oerr != nil {
			probes[i].TargetErr = oerr.Error()
		} else if uid, rerr := pr.ReadUID(); rerr != nil {
			probes[i].TargetErr = rerr.Error()
		} else {
			probes[i].Target = uid
		}
	}
	return probes, err
}

// ---- the reference board (decision 103) ----

func (c *connState) refJSONLocked() map[string]any {
	return map[string]any{
		"connected": c.ref.board != nil,
		"port":      c.ref.port,
		"firmware":  c.ref.firmware,
		"error":     c.ref.err,
	}
}

// refBoard is the reference board's connection, nil when there is none. The
// executor takes it as ptseq.Runner.Ref (PORTTOOL-FLOW.md C.3.7).
func (s *Server) refBoard() *ptboard.Board {
	s.conn.mu.Lock()
	defer s.conn.mu.Unlock()
	return s.conn.ref.board
}

// handleRef connects ({"port": "COM7"} or "sim"), disconnects ({"port": ""})
// or, on GET, reports the reference board.
func (s *Server) handleRef(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Port string `json:"port"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, 400, m("go.ref.bad_request"))
			return
		}
		if body.Port == "" {
			s.closeRef()
		} else if x, ok := s.openRef(body.Port); !ok {
			writeJSON(w, 200, map[string]any{"error": x})
			return
		}
	}
	s.conn.mu.Lock()
	out := s.conn.refJSONLocked()
	s.conn.mu.Unlock()
	writeJSON(w, 200, out)
}

func (s *Server) openRef(port string) (msg, bool) {
	s.mu.Lock()
	control, ctrlRW := s.portNam, s.ctrlRW
	s.mu.Unlock()
	// Two simulated boards are two processes; two real ones cannot share a port.
	if !simboard.IsSim(port) && strings.EqualFold(port, control) {
		return m("go.ref.is_control", "port", port), false
	}
	// The board under test's own USB port is never the reference board (decision 163).
	if bad := usbOwnerBad(port, s.uidNow()); bad != nil {
		return *bad, false
	}
	s.closeRef()

	rw, err := s.Open(port, serialx.DefaultBaud)
	if err != nil {
		return m("go.ref.open_failed", "port", port, "detail", err), false
	}
	// Two simulated boards get the default DO->DI wiring between them, as
	// porttool run --ref does (simboard.OpenPair; PORTTOOL-FLOW.md C.3.7).
	if ctrlRW != nil && simboard.IsSim(control) && simboard.IsSim(port) {
		simboard.Link(ctrlRW, rw)
	}
	b := ptboard.New(rw, 0)
	caps, err := b.Caps()
	if err != nil {
		_ = b.Close()
		return m("go.ref.no_caps", "port", port, "detail", err.Error()), false
	}

	uid, _ := uidOf(b)
	s.conn.mu.Lock()
	s.conn.ref = refConn{board: b, port: port, firmware: caps.Version, uid: uid}
	s.conn.mu.Unlock()
	go s.watchRef(b)
	s.say(m("go.ref.up", "port", port, "firmware", caps.Version))
	return msg{}, true
}

// watchRef keeps the row from saying "connected" over a cable that came out.
func (s *Server) watchRef(b *ptboard.Board) {
	<-b.Lost()
	s.conn.mu.Lock()
	if s.conn.ref.board != b {
		s.conn.mu.Unlock()
		return
	}
	port := s.conn.ref.port
	s.conn.ref.board = nil
	s.conn.ref.err = m("go.ref.lost", "port", port)
	s.conn.mu.Unlock()
	_ = b.Close()
	s.say(m("go.ref.lost", "port", port))
}

func (s *Server) closeRef() {
	s.conn.mu.Lock()
	b, port := s.conn.ref.board, s.conn.ref.port
	s.conn.ref = refConn{}
	s.conn.mu.Unlock()
	if b != nil {
		_ = b.Close()
		s.say(m("go.ref.down", "port", port))
	}
}
