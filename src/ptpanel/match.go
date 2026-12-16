package ptpanel

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptmatch"
	"PortTool/src/ptproto"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/slcan"
)

// Automatic adapter matching (decision 146): the control port found by asking
// for pt.caps, the RS485 and CAN rows of the connection block filled from
// what pt.run match heard. $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.6,
// automatic adapter matching.

// matchListenMS is how long the board listens for tokens.
const matchListenMS = 3000

// matchControlWait bounds one candidate's pt.caps answer when finding the control port.
const matchControlWait = 1500 * time.Millisecond

type matchState struct {
	mu      sync.Mutex
	running bool
	done    chan struct{}  // closed when the claimed run ends
	board   *ptboard.Board // the connection the result belongs to
	matchResult
}

type matchResult struct {
	at      time.Time
	sim     bool
	terms   map[string]termResult
	unseen  []msg
	skipped []skippedPort
	err     msg
}

type termResult struct {
	OK  bool   `json:"ok"`
	COM string `json:"com"`
	Why msg    `json:"why"`
}

type skippedPort struct {
	COM string `json:"com"`
	Why msg    `json:"why"`
}

func (s *Server) matchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/match", s.handleMatch)
	mux.HandleFunc("/api/match/control", s.handleMatchControl)
}

// handleMatch starts matching again (POST) and answers with where it stands;
// the result arrives with the once-a-second /api/conn.
func (s *Server) handleMatch(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	if r.Method == http.MethodPost {
		var body struct {
			// Fresh: a person pressed 自动找 / 重试 (decision 263): the choices
			// this search does not confirm are forgotten, not kept.
			Fresh bool `json:"fresh"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if b == nil {
			writeJSON(w, 200, map[string]any{"error": m("go.match.need_control")})
			return
		}
		// Claimed before answering, so the answer already says running.
		if done := s.claimMatch(b); done != nil {
			go s.completeMatch(b, done, body.Fresh)
		}
	}
	writeJSON(w, 200, map[string]any{"match": s.matchJSON()})
}

// matchJSON is the result for the board connected now; nil before the first run.
func (s *Server) matchJSON() any {
	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	st := &s.matchSt
	st.mu.Lock()
	defer st.mu.Unlock()
	if b == nil || st.board != b {
		return nil
	}
	terms := st.terms
	if terms == nil {
		terms = map[string]termResult{}
	}
	at := int64(0)
	if !st.at.IsZero() {
		at = st.at.UnixMilli()
	}
	unseen, skipped := st.unseen, st.skipped
	if unseen == nil {
		unseen = []msg{}
	}
	if skipped == nil {
		skipped = []skippedPort{}
	}
	return map[string]any{
		"running": st.running,
		"at":      at,
		"sim":     st.sim,
		"terms":   terms,
		"unseen":  unseen,
		"skipped": skipped,
		"error":   st.err,
	}
}

// claimMatch marks a run for b as started and returns the channel
// completeMatch closes; nil when one already is running.
func (s *Server) claimMatch(b *ptboard.Board) chan struct{} {
	st := &s.matchSt
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running && st.board == b {
		return nil
	}
	st.running, st.board, st.done = true, b, make(chan struct{})
	return st.done
}

// waitMatch lets a claimed match finish before a test starts: the match holds
// the CANable and the serial adapters open (PORTTOOL-FLOW.md C.3.6 in $PROD).
func (s *Server) waitMatch() {
	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	st := &s.matchSt
	st.mu.Lock()
	done := st.done
	if !st.running || st.board != b {
		done = nil
	}
	st.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(matchWaitMax):
	}
}

// matchWaitMax bounds waitMatch: opening the adapters, the board's listen and its reply.
const matchWaitMax = 30 * time.Second

func (s *Server) completeMatch(b *ptboard.Board, done chan struct{}, fresh bool) {
	defer close(done)
	st := &s.matchSt
	res, ran := s.doMatch(b, fresh)

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.board != b {
		return
	}
	st.running = false
	if ran {
		res.at = time.Now()
		st.matchResult = res
	}
}

// termNames are how the two terminals are named on the panel.
var termNames = map[string]string{ptmatch.TermRS485: "RS485", ptmatch.TermCAN: "CAN"}

// doMatch does the work; ran is false when nothing could be tried at all
// (a fake board in a test, no access to this PC's ports).
func (s *Server) doMatch(b *ptboard.Board, fresh bool) (res matchResult, ran bool) {
	s.mu.Lock()
	if s.board != b {
		s.mu.Unlock()
		return res, false
	}
	port, rw, caps := s.portNam, s.ctrlRW, s.caps
	s.mu.Unlock()
	res.sim = simboard.IsSim(port)

	manual := func(why msg) map[string]termResult {
		return map[string]termResult{
			ptmatch.TermRS485: {Why: why},
			ptmatch.TermCAN:   {Why: why},
		}
	}

	// A board behind a tcp: port (the fixture image in Renode) is not wired to
	// this PC's adapters: none is opened and none sends a token.
	if _, ok := simboard.TCPAddr(port); ok {
		res.terms = manual(m("go.match.remote_board"))
		return res, true
	}

	var adapters []ptmatch.Adapter
	src := map[int]ptmatch.Source{}
	add := func(a ptmatch.Adapter, can bool) {
		adapters = append(adapters, a)
		src[len(adapters)] = ptmatch.Source{Name: a.Name(), CAN: can}
	}
	defer func() {
		for _, a := range adapters {
			_ = a.Close()
		}
	}()

	if res.sim {
		serial, can, err := simboard.MatchAdapters(rw)
		if err != nil {
			return res, false
		}
		for _, a := range serial {
			add(a, false)
		}
		add(can, true)
	} else {
		if s.MatchPorts == nil || s.MatchOpen == nil {
			return res, false
		}
		// Every adapter this panel holds open for RS485 or CAN is let go first,
		// so it takes part like any other: only a port another program holds
		// stays out (decision 263).
		for _, t := range []string{ptmatch.TermRS485, ptmatch.TermCAN} {
			s.unbindLink(t)
		}
		serial, can, skipped, err := s.openCandidates(port)
		res.skipped = skipped
		if err != nil {
			res.err = m("go.match.failed", "detail", err)
			res.terms = manual(res.err)
			return res, true
		}
		for _, a := range serial {
			add(a, false)
		}
		for _, a := range can {
			add(a, true)
		}
	}
	if p, ok := caps.Port("match"); !ok || !hasRun(p, "match") {
		res.terms = manual(m("go.match.old_firmware"))
		return res, true
	}
	for _, t := range []string{ptmatch.TermRS485, ptmatch.TermCAN} {
		if p, ok := caps.Port(t); ok && p.Running {
			res.terms = manual(m("go.match.busy"))
			return res, true
		}
	}

	reply := ptmatch.Reply{RS485OK: true, CANOK: true}
	if len(adapters) > 0 {
		s.say(m("go.match.start", "n", len(adapters)))
		r, err := ptmatch.Listen(b, adapters, matchListenMS)
		// Closed before anything is bound: a port is open only once at a time.
		for _, a := range adapters {
			_ = a.Close()
		}
		adapters = nil
		if err != nil {
			res.err = m("go.match.failed", "detail", err)
			res.terms = manual(res.err)
			s.say(res.err)
			return res, true
		}
		if r.Busy {
			res.terms = manual(m("go.match.busy"))
			return res, true
		}
		reply = r
	}

	outcomes, unseen := ptmatch.Decide(reply, src)
	res.terms = map[string]termResult{}
	for _, t := range []string{ptmatch.TermRS485, ptmatch.TermCAN} {
		o := outcomes[t]
		tr := termResult{OK: o.OK, COM: o.COM, Why: s.matchWhy(t, o, res.sim, caps)}
		// A recognised adapter is chosen, not opened (decision 168); the simulated
		// board plays its own peers.
		if o.OK && !res.sim {
			s.Ports.SetPeer(t, o.COM, serialx.DefaultBaud)
		} else if fresh && !res.sim {
			// Searched from scratch: an old choice this search did not confirm
			// is not kept (decision 263).
			s.Ports.ForgetPeer(t)
		}
		res.terms[t] = tr
		s.say(tr.Why)
	}
	for _, name := range unseen {
		x := m("go.match.unseen", "com", name)
		res.unseen = append(res.unseen, x)
		s.say(x)
	}
	return res, true
}

func hasRun(p ptproto.Port, target string) bool {
	for _, r := range p.Runs {
		if r == target {
			return true
		}
	}
	return false
}

// matchWhy is the sentence for one terminal's outcome.
func (s *Server) matchWhy(term string, o ptmatch.Outcome, sim bool, caps ptproto.Caps) msg {
	name := termNames[term]
	pins := ""
	if p, ok := caps.Port(term); ok {
		pins = p.Term
	}
	coms := strings.Join(o.COMs, ", ")
	switch o.Why {
	case ptmatch.WhyMatched:
		if sim {
			return m("go.match.ok_sim", "com", o.COM, "term", name)
		}
		if term == ptmatch.TermCAN {
			return m("go.match.ok_can", "com", o.COM)
		}
		return m("go.match.ok_rs485", "com", o.COM)
	case ptmatch.WhySilent:
		return m("go.match.silent", "term", name, "pins", pins)
	case ptmatch.WhyGarbage:
		if term == ptmatch.TermCAN {
			return m("go.match.garbage_can")
		}
		return m("go.match.garbage_rs485")
	case ptmatch.WhySeveral:
		return m("go.match.several", "term", name, "coms", coms)
	case ptmatch.WhyCrossed:
		return m("go.match.crossed", "term", name, "coms", coms)
	case ptmatch.WhyNotUp:
		return m("go.match.not_up", "term", name)
	case ptmatch.WhyNoAdapter:
		if term == ptmatch.TermCAN {
			return m("go.match.no_canable")
		}
		return m("go.match.no_serial")
	}
	return m("go.match.failed", "detail", o.Why)
}

// skipWhy words why a port is never written to.
var skipWhy = map[ptmatch.Skip]string{
	ptmatch.SkipBluetooth: "go.match.skip.bluetooth",
	ptmatch.SkipSTLink:    "go.match.skip.stlink",
	ptmatch.SkipBoardUSB:  "go.match.skip.board_usb",
}

// candidatePorts lists this PC's ports, minus the ones never written to: the
// classes ptmatch.Classify names, the board's control port and the reference
// board's port. Each is named as what it is, not as 占用: only a port another
// program holds is that (decision 263). CANables come back apart.
func (s *Server) candidatePorts(control string) (serial, canable []string, skipped []skippedPort, err error) {
	if s.MatchPorts == nil {
		return nil, nil, nil, nil // a test server with no port lister
	}
	ports, err := s.MatchPorts()
	if err != nil {
		return nil, nil, nil, err
	}
	s.conn.mu.Lock()
	ref := s.conn.ref.port
	s.conn.mu.Unlock()
	for _, p := range ports {
		switch {
		case control != "" && strings.EqualFold(p.Name, control):
			skipped = append(skipped, skippedPort{COM: p.Name, Why: m("go.match.skip.control")})
			continue
		case ref != "" && strings.EqualFold(p.Name, ref):
			skipped = append(skipped, skippedPort{COM: p.Name, Why: m("go.match.skip.ref")})
			continue
		}
		switch k := ptmatch.Classify(p); k {
		case ptmatch.SkipNone:
			serial = append(serial, p.Name)
		case ptmatch.SkipCANable:
			canable = append(canable, p.Name)
		default:
			skipped = append(skipped, skippedPort{COM: p.Name, Why: m(skipWhy[k])})
		}
	}
	return serial, canable, skipped, nil
}

// openCandidates opens every candidate adapter; one that will not open is
// listed with the reason, not fatal.
func (s *Server) openCandidates(control string) (serial, can []ptmatch.Adapter, skipped []skippedPort, err error) {
	sc, cc, skipped, err := s.candidatePorts(control)
	if err != nil {
		return nil, nil, skipped, err
	}
	for _, com := range sc {
		rw, err := s.MatchOpen(com, serialx.DefaultBaud)
		if err != nil {
			skipped = append(skipped, skippedPort{COM: com, Why: m("go.match.skip.open_failed", "detail", err)})
			continue
		}
		serial = append(serial, &ptmatch.Serial{COM: com, RW: rw})
	}
	for _, com := range cc {
		rw, err := s.MatchOpen(com, serialx.DefaultBaud)
		if err == nil {
			var a *slcan.Adapter
			if a, err = slcan.Open(rw, slcan.DefaultBitrate); err == nil {
				can = append(can, &ptmatch.CAN{COM: com, A: a})
				continue
			}
			_ = rw.Close()
		}
		skipped = append(skipped, skippedPort{COM: com, Why: m("go.match.skip.open_failed", "detail", err)})
	}
	return serial, can, skipped, nil
}

// bindSerialPeer opens a serial adapter as a link port's far end; the choice
// itself is recorded by handleLink (decision 168).
func (s *Server) bindSerialPeer(boardPort, com string, baud int) (*linkPort, error) {
	s.unbindLink(boardPort)
	l, err := s.bindLink(boardPort, com, baud)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.links == nil {
		s.links = map[string]*linkPort{}
	}
	s.links[boardPort] = l
	p, _ := s.caps.Port(boardPort)
	s.mu.Unlock()
	// Bound after the session started: take up its mode (PORTTOOL-FLOW.md B.9).
	if p.Running {
		l.setMode(p.Values["mode"])
	}
	s.say(m("go.link.serial_up", "port", boardPort, "com", com, "baud", l.Baud))
	return l, nil
}

// handleMatchControl finds the control port: every candidate is asked for
// pt.caps; exactly one fixture answer is the control port. A control port this
// panel has open is closed first and searched like the others (decision 263,
// user 2026-12-16): only a port another program holds is 占用. Refused while a
// test runs, which the closing would stop.
func (s *Server) handleMatchControl(w http.ResponseWriter, r *http.Request) {
	if s.MatchPorts == nil || s.MatchOpen == nil {
		writeJSON(w, 200, map[string]any{"error": m("go.match.ctl.off")})
		return
	}
	s.mu.Lock()
	connected, was := s.board != nil, s.portNam
	s.mu.Unlock()
	if connected && !s.libIdle() {
		writeJSON(w, 200, map[string]any{"error": m("go.match.ctl.testing")})
		return
	}
	// The station's own reconnect (line.go rdAttach) waits until the search is over.
	s.ctlSearch.Store(true)
	defer s.ctlSearch.Store(false)
	if connected {
		s.disconnect()
		s.say(m("go.match.ctl.cut", "com", was))
	}
	serial, canable, skipped, err := s.candidatePorts("")
	if err != nil {
		writeJSON(w, 200, map[string]any{"error": m("go.ports.list_failed", "detail", err)})
		return
	}
	for _, com := range canable {
		skipped = append(skipped, skippedPort{COM: com, Why: m("go.match.skip.canable")})
	}
	found, tried := ptmatch.FindControl(serial, s.MatchOpen, matchControlWait)

	list := make([]skippedPort, 0, len(tried)+len(skipped))
	for _, t := range tried {
		why := m("go.match.ctl.no_answer")
		switch t.Why {
		case "answered":
			why = m("go.match.ctl.answered", "firmware", t.Detail)
		case "open_failed":
			// 占用 apart from 打不开 by the OS error code, not its text (decision 213).
			if t.Kind == serialx.OpenInUse {
				why = m("go.match.skip.in_use_err", "detail", errors.New(t.Detail))
			} else {
				why = m("go.match.skip.open_failed", "detail", errors.New(t.Detail))
			}
		}
		list = append(list, skippedPort{COM: t.COM, Why: why})
	}
	list = append(list, skipped...)
	out := map[string]any{"tried": list}
	switch len(found) {
	case 1:
		out["found"] = found[0].COM
		out["firmware"] = found[0].Firmware
		s.say(m("go.match.ctl.found", "com", found[0].COM, "firmware", found[0].Firmware))
	case 0:
		// Short, exact headline (decision 213, user 2026-12-04 「越简单明确越好」);
		// the per-port 'tried' list above carries the specifics, and a port that
		// would not open or is in use is named at the top as the likely cause,
		// not left buried (the COM3 incident).
		var busy []string
		for _, t := range tried {
			if t.Why == "open_failed" {
				busy = append(busy, t.COM)
			}
		}
		if len(busy) > 0 {
			out["error"] = m("go.match.ctl.none_busy", "busy", strings.Join(busy, ", "))
		} else {
			out["error"] = m("go.match.ctl.none", "n", len(tried))
		}
	default:
		coms := make([]string, len(found))
		for i, f := range found {
			coms[i] = f.COM
		}
		out["error"] = m("go.match.ctl.many", "coms", strings.Join(coms, ", "))
	}
	writeJSON(w, 200, out)
}
