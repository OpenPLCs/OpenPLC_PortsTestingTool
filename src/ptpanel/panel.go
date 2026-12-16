package ptpanel

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"PortTool/src/portmap"
	"PortTool/src/ptboard"
	"PortTool/src/ptitems"
	"PortTool/src/ptmatch"
	"PortTool/src/ptproto"
	"PortTool/src/ptspec"
	"PortTool/src/ptstages"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

//go:embed web
var webFS embed.FS

// Server holds the one board connection the panel is driving and the far ends
// bound to its link ports.
type Server struct {
	// tplCfg is the template version the station's board runs on (C.3.10 「模板」).
	tplMu sync.Mutex
	// Station is this panel's station number on the fixture line.
	Station int
	tplCfg  *stageCfgs

	// Open is how a serial port is obtained; tests put a fake board here.
	Open func(name string, baud int) (io.ReadWriteCloser, error)

	// Version goes into plan-run reports, tracing a result to the build that judged it.
	Version string

	// Stages is what runs each step of a full fixture test. New fills steps
	// 2, 4 and 5; step 6 is built from the delivery's files when this map has
	// none (full.go stepWhy). Tests put fakes here, the same seam as Open.
	Stages map[ptstages.Step]ptstages.Func
	full   fullState

	// RunItems runs catalogue items for the configured steps 2 and 4; nil
	// records those steps ERROR. Contract: ItemRunner in stagecfg.go.
	RunItems ItemRunner

	mu      sync.Mutex
	board   *ptboard.Board
	ctrlRW  io.ReadWriteCloser // the stream under board; simboard.Link wires a simulated reference board to it
	portNam string
	baud    int    // the control port's, for reopening it under the same name (reconnect.go)
	uid     string // the connected board's UID once /api/uid asked; "" until then
	knxTx   string // the same pt.id's knx_tx= (ptproto.ID.KNXTx): "" released circuit, "idle_high" the test build
	caps    ptproto.Caps
	capsErr msg
	// Why the control port stopped working while still connected: an
	// unplugged adapter, a board that lost power. Shown until disconnect.
	linkErr msg

	// The board's echo frames are always answered: RS232's no-miss criterion
	// and its unplug recovery depend on it (decision 175).
	echoStop func()
	echoNote string // the last thing that went wrong, shown once rather than spammed

	// The "持续" run in flight, if any: the PC's own clock for it, and the
	// goroutine renewing the board's deadman. See hold.go.
	run *timedRun
	// Held while a timed run joins or leaves the shared deadman (decision 205).
	holdMu sync.Mutex

	// The far ends of the loop=link sessions, keyed by the board's port name;
	// a loop=link counter only closes when one is bound.
	links map[string]*linkPort
	// linkGen counts each port's pt.stop, so a far end still being opened for
	// a session that has ended is closed instead of kept (openChosenLink).
	linkGen map[string]int

	// Lines the panel itself produced, kept apart from the board's events so
	// they are not read as evidence from the hardware.
	emitRing    []panelEvent
	emitSubs    map[int]chan panelEvent
	emitNextSub int
	emitSeq     uint64

	// The connection block: board clock, reference board, ST-Link. conn.go.
	conn connState
	// The board's network address for the 网口 row. boardip.go.
	ip boardIP
	// Held while the AI card peeks at a reading and while a test starts, so
	// the peek's short ain session never overlaps a test's. peek.go.
	peekMu sync.Mutex

	// The item runner behind the top-right Start, and the questions it puts
	// to the person at the bench. library.go, ask.go.
	lib  libState
	asks asker

	// The analog reference chosen on the AI card: external is sent again
	// whenever a board connects (vref.go, decision 158).
	vrefExt bool

	// MatchPorts and MatchOpen are how adapter matching (match.go, decision
	// 146) lists and opens this PC's serial ports. New leaves them nil, which
	// keeps matching off real ports (tests); Serve sets them.
	MatchPorts func() ([]serialx.PortInfo, error)
	MatchOpen  func(name string, baud int) (io.ReadWriteCloser, error)
	matchSt    matchState

	// One fixture station's own pieces (decision 190, PORTTOOL-FLOW.md C.3.10):
	// its adapter mapping (nil is porttool_ports.json), its ST-Link's serial
	// number ("" is whichever is plugged in), and its board's SD slot lock.
	Ports    *portmap.Map
	STLinkSN string
	sdfMu    sync.Mutex
	// simBoard: the station's board is the simulated one, chosen in the
	// registration's ST-Link row (no ST-Link, control port "sim"). Nothing
	// looks for real ST-Links or KNX interfaces by itself then (user
	// 2026-12-16: 「选了模拟板以后，一切都按照模拟板的内容继续」).
	simBoard atomic.Bool
	// ctlSearch: 自动找 for the control port is running (match.go): the
	// station's own reconnect leaves the ports alone meanwhile (decision 263).
	ctlSearch atomic.Bool

	// det is the cached ST-Link detection for this station (decision 218/219):
	// detection is an EVENT, not a loop (stflow.go). Guarded by detMu.
	detMu sync.Mutex
	det   stDetect
}

// New returns a panel that talks to real serial ports.
func New() *Server {
	s := &Server{
		Open: simboard.OpenPort,
	}
	s.Stages = map[ptstages.Step]ptstages.Func{
		ptstages.Functional: s.configStep(ptitems.Func),
		ptstages.Safety:     s.safetyStep,
	}
	s.RunItems = s.runItems
	return s
}

// Handler is the panel's whole HTTP surface: the embedded page plus /api.
func (s *Server) Handler() http.Handler { return s.routes() }

// Close drops the board connection, if there is one.
func (s *Server) Close() { s.disconnect(); s.closeRef() }

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err) // the files are embedded at build time; this cannot fail at run time
	}
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			s.handleIndex(w, r)
			return
		}
		// Asked again on every load, so a rebuilt PortTool's page is never an old cached one.
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	// Browsers ask for this unprompted, and a 404 for it lands in the
	// console next to errors that matter.
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/ports", s.handlePorts)
	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/specs/reset", s.handleSpecsReset)
	mux.HandleFunc("/api/connect", s.handleConnect)
	mux.HandleFunc("/api/disconnect", s.handleDisconnect)
	mux.HandleFunc("/api/command", s.handleCommand)
	mux.HandleFunc("/api/analog/peek", s.handlePeek)
	mux.HandleFunc("/api/events", s.handleEvents)
	mux.HandleFunc("/api/link", s.handleLink)
	mux.HandleFunc("/api/release", s.handleRelease)
	mux.HandleFunc("/api/unlink", s.handleUnlink)
	mux.HandleFunc("/api/criteria", s.handleCriteria)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/cal/burn", s.handleCalBurn)
	mux.HandleFunc("/api/items", s.handleItems)
	mux.HandleFunc("/api/stagecfg", s.handleStageCfg)
	mux.HandleFunc("/api/memo", s.handlePageMemo)
	mux.HandleFunc("/api/uid", s.handleUID)
	s.planRoutes(mux)
	s.fullRoutes(mux)
	s.libRoutes(mux)
	s.connRoutes(mux)
	s.analogRoutes(mux)
	s.refRoutes(mux)
	s.sdfileRoutes(mux)
	s.matchRoutes(mux)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Every message the panel shows a person is written here, in plain language,
// saying what to do next rather than what failed internally.
func writeErr(w http.ResponseWriter, code int, x msg) {
	writeJSON(w, code, map[string]any{"error": x})
}

func (s *Server) handlePorts(w http.ResponseWriter, r *http.Request) {
	ports, err := serialx.List()
	if err != nil {
		writeErr(w, 500, m("go.ports.list_failed", "detail", err))
		return
	}
	out := make([]map[string]any, 0, len(ports)+1)
	for _, p := range ports {
		out = append(out, map[string]any{
			"name":  p.Name,
			"label": p.Label(),
			"usb":   p.IsUSB,
			// The connection area leaves these out unless asked (decision 162).
			"bt": ptmatch.Classify(p) == ptmatch.SkipBluetooth,
			// Only the CAN row takes it, and a fresh one is picked only there.
			"canable": ptmatch.Classify(p) == ptmatch.SkipCANable,
			// Matched against a board's USB serial to find its own port (decision 163).
			"serial": p.Serial,
		})
	}

	// The simulated board is always listed; when its binary is missing the row
	// says why and cannot be picked, since a silent absence leaves nothing to go on.
	if path, err := simboard.Find(); err == nil {
		out = append(out, map[string]any{
			"name":  simboard.PortName,
			"label": m(simboard.LabelKey),
			"usb":   false,
			"path":  path,
		})
	} else {
		out = append(out, map[string]any{
			"name":        simboard.PortName,
			"label":       m(simboard.LabelKey),
			"usb":         false,
			"unavailable": msgOf(err),
		})
	}

	// A board whose command port is a socket (the fixture image in Renode) is
	// listed only when the environment names it: nothing can discover it.
	if name, addr := simboard.TCPBoard(); name != "" {
		out = append(out, map[string]any{
			"name":  name,
			"label": m("go.tcp.label", "addr", addr),
			"usb":   false,
		})
	}

	writeJSON(w, 200, map[string]any{"ports": out})
}

// portJSON is one row of the port tree, rendered straight from pt.caps: the
// panel has no port list of its own.
func portJSON(p ptproto.Port) map[string]any {
	// Per-channel parameters handed over split, one control per channel.
	perCh := map[string]map[int]int{}
	for _, param := range p.Params {
		if v := p.ChannelValues(param); v != nil {
			perCh[param] = v
		}
	}
	// What each parameter accepts comes from the firmware, so a dropdown offers
	// exactly the values the board takes.
	limits := map[string]any{}
	for name, l := range p.Limits {
		limits[name] = map[string]any{
			"spec": l.Spec,
			"enum": l.Enum,
			"min":  l.Min,
			"max":  l.Max,
		}
	}
	return map[string]any{
		"perChannel": perCh,
		"limits":     limits,
		"name":       p.Name,
		"board":      p.Board,
		"kind":       string(p.Kind),
		"blk":        p.Block,
		"term":       p.Term,
		"channels":   p.Channels,
		"terminals":  p.TerminalLabels(),
		"loop":       string(p.Loop),
		"params":     p.Params,
		"values":     p.Values,
		"running":    p.Running,
		"runs":       p.Runs,
		"info":       p.Info,
	}
}

// linksLocked is every bound peer's snapshot; s.mu held.
func (s *Server) linksLocked() map[string]any {
	links := map[string]any{}
	for name, l := range s.links {
		links[name] = l.snapshot()
	}
	return links
}

func (s *Server) stateJSON() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := map[string]any{
		"connected": s.board != nil,
		"port":      s.portNam,
		"capsError": s.capsErr,
		"linkError": s.linkErr,
		"echoNote":  s.echoNote,
		"tool":      s.Version,
		// Marks a throwaway test instance so the page can never be mistaken for
		// the real panel (decision 214).
		"testInstance": isTestInstance,
	}
	// Which limit set produced the ticks on screen; without it a verdict cannot be checked later.
	cName, cLimits, cProblem := criteriaSource()
	st["criteriaPlan"] = cName
	st["criteriaLimits"] = cLimits
	st["criteriaProblem"] = cProblem
	st["links"] = s.linksLocked()
	st["boardIP"] = s.ipJSON()
	st["run"] = s.runStateJSON()
	if s.board != nil {
		ports := make([]map[string]any, 0, len(s.caps.Ports))
		for _, p := range s.caps.Ports {
			ports = append(ports, portJSON(p))
		}
		st["firmware"] = s.caps.Version
		// A build for another KNX TX circuit has the same version number;
		// the page shows the variant right after it (C.3.6 「顶栏」).
		st["knxTx"] = s.knxTx
		st["ports"] = ports
	}
	// The adapters chosen last time, sent with every state.
	// A port-specs.json an older PortTool left beside the exe still judges
	// (never replaced silently, decision 255), but the top bar offers to put
	// this build's initial values back (decision 258).
	if src := ptspec.InUse(); src.Stale {
		st["specStale"] = map[string]any{
			"fileVersion":    src.Version,
			"initialVersion": ptspec.InitialVersion(),
		}
	}
	st["saved"] = s.Ports.Saved()
	return st
}

// handleLink records the adapter chosen for a loop=link port without opening
// it: a test opens it when it starts and closes it when it ends (decision 168).
func (s *Server) handleLink(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port string `json:"port"` // the board's port name, e.g. "rs485"
		COM  string `json:"com"`
		Baud int    `json:"baud"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Port == "" || body.COM == "" {
		writeErr(w, 400, m("go.link.bad_request"))
		return
	}

	s.mu.Lock()
	p, found := s.caps.Port(body.Port)
	s.mu.Unlock()
	if !found {
		writeErr(w, 400, m("go.link.no_such_port", "port", body.Port))
		return
	}
	if p.Loop != ptproto.LoopLink {
		// A peer on a port that answers on the control port does nothing.
		writeErr(w, 400, m("go.link.no_link_loop", "port", body.Port))
		return
	}
	if body.COM == s.portNam {
		writeErr(w, 400, m("go.link.is_control"))
		return
	}
	// The board USB row takes the board under test's own port, never the
	// reference board's (decision 163).
	if body.Port == "usb" {
		_, refUID := s.connUIDs()
		if bad := usbOwnerBad(body.COM, refUID); bad != nil {
			writeJSON(w, 200, map[string]any{"error": *bad})
			return
		}
	}
	if body.Port == ptmatch.TermRS485 && s.isCANable(body.COM) {
		writeJSON(w, 200, map[string]any{"error": m("go.link.canable_not_rs485", "com", body.COM)})
		return
	}
	baud := body.Baud
	if baud == 0 {
		baud = serialx.DefaultBaud
	}
	s.Ports.SetPeer(body.Port, body.COM, baud)
	writeJSON(w, 200, s.stateJSON())
}

// isCANable says com is a CANable on this PC's port list; false when the list
// cannot be read.
func (s *Server) isCANable(com string) bool {
	if s.MatchPorts == nil {
		return false
	}
	ports, err := s.MatchPorts()
	if err != nil {
		return false
	}
	for _, p := range ports {
		if strings.EqualFold(p.Name, com) {
			return ptmatch.Classify(p) == ptmatch.SkipCANable
		}
	}
	return false
}

func (s *Server) handleUnlink(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port string `json:"port"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Port == "" {
		writeErr(w, 400, m("go.link.no_unbind"))
		return
	}
	s.unbindLink(body.Port)
	// A person unbinding forgets the adapter; unbindAllLinks on disconnect does not.
	s.Ports.ForgetPeer(body.Port)
	writeJSON(w, 200, s.stateJSON())
}

func (s *Server) unbindLink(boardPort string) {
	s.mu.Lock()
	l := s.links[boardPort]
	delete(s.links, boardPort)
	s.mu.Unlock()
	if l != nil {
		l.stop()
		s.say(m("go.link.down", "port", l.Board, "com", l.COM))
	}
}

func (s *Server) unbindAllLinks() {
	s.mu.Lock()
	names := make([]string, 0, len(s.links))
	for name := range s.links {
		names = append(names, name)
	}
	s.mu.Unlock()
	for _, n := range names {
		s.unbindLink(n)
	}
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.stateJSON())
}

// handleSpecsReset writes this build's initial pass limits back into the
// port-specs.json beside the exe, the same as `PortTool specs --reset`
// (decision 255). It is how the top bar's stale-file notice puts the initial
// values back (decision 258); nothing happens on its own.
func (s *Server) handleSpecsReset(w http.ResponseWriter, r *http.Request) {
	path, err := ptspec.DefaultPath()
	if err != nil {
		writeErr(w, 500, m("go.specs.no_path"))
		return
	}
	if err := ptspec.Reset(path); err != nil {
		writeErr(w, 500, m("go.specs.reset_failed", "err", err.Error()))
		return
	}
	ptitems.ApplySpecs()
	s.say(m("go.specs.reset_done", "version", ptspec.Version()))
	writeJSON(w, 200, s.stateJSON())
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port string `json:"port"`
		Baud int    `json:"baud"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Port == "" {
		writeErr(w, 400, m("go.connect.no_port"))
		return
	}
	if body.Baud == 0 {
		body.Baud = serialx.DefaultBaud
	}

	s.disconnect()

	port, err := s.Open(body.Port, body.Baud)
	if err != nil {
		writeErr(w, 400, m("go.connect.open_failed", "port", body.Port, "detail", err))
		return
	}

	b := ptboard.New(port, 0)
	caps, capsErr := b.Caps()
	advice := msg{}
	if capsErr != nil {
		advice = noCapsAdvice(port, capsErr) // may wait briefly; kept outside the lock
	}

	s.mu.Lock()
	s.board = b
	s.ctrlRW = port
	s.portNam = body.Port
	s.baud = body.Baud
	s.uid, s.knxTx = "", ""
	s.Ports.SetControl(body.Port)
	s.caps = caps
	s.capsErr = msg{}
	s.linkErr = msg{}
	if capsErr != nil {
		// Stay connected: the log pane shows whatever the board is saying.
		s.capsErr = advice
	}
	s.mu.Unlock()

	// After caps is stored: the responder needs to know the loop=ctrl ports.
	stopEcho := s.runEchoResponder(b)
	s.mu.Lock()
	s.echoStop = stopEcho
	s.mu.Unlock()
	go s.watchLost(b, port)
	if capsErr == nil {
		s.resendVref(b)
		s.startIPProbe(b, caps)
		// Once per connect, after the address probe so the two do not take
		// turns on the command line; then on the row's button (decision 146).
		// Claimed now, so a test started meanwhile waits for it (waitMatch).
		s.mu.Lock()
		ipDone := s.ip.done
		s.mu.Unlock()
		if done := s.claimMatch(b); done != nil {
			go func() {
				if ipDone != nil {
					<-ipDone
				}
				s.completeMatch(b, done, false)
			}()
		}
	}

	writeJSON(w, 200, s.stateJSON())
}

// simExit waits up to a second for the simulated board's exit code. Its pipe
// closes as it exits, so a read fails a moment before the code is reaped.
func simExit(port io.ReadWriteCloser) (code int, exited bool) {
	for i := 0; i < 20; i++ {
		if code, exited = simboard.Exited(port); exited {
			return code, true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0, false
}

// noCapsAdvice says why a freshly opened port gave no pt.caps. The simulated
// board gets its own wording: firmware flags, baud and terminals mean nothing
// for a program on this PC, and its exit code is the one fact that does.
func noCapsAdvice(port io.ReadWriteCloser, capsErr error) msg {
	if path := simboard.Path(port); path != "" {
		if code, exited := simExit(port); exited {
			return m("go.caps.sim_exited", "code", code, "path", path)
		}
		return m("go.caps.sim_old", "detail", capsErr)
	}
	return m("go.caps.no_answer", "detail", capsErr)
}

// watchLost says so when the control port dies under a connected panel
// (decision 77). A disconnect clears s.board first, so it is not reported as a loss.
func (s *Server) watchLost(b *ptboard.Board, port io.ReadWriteCloser) {
	<-b.Lost()
	why := m("go.lost.no_data")
	if err := b.Err(); err != nil {
		why = msgOf(err)
	}
	lost := m("go.lost.control", "why", why)
	if path := simboard.Path(port); path != "" {
		if code, exited := simExit(port); exited {
			lost = m("go.lost.sim_exited", "code", code, "path", path)
		} else {
			lost = m("go.lost.sim", "why", why)
		}
	}
	s.mu.Lock()
	if s.board != b {
		s.mu.Unlock()
		return
	}
	s.linkErr = lost
	s.mu.Unlock()
	s.say(m("go.alert.lost", "msg", lost))
	s.stopTimedRun(m("go.reason.control_lost"))
	s.stopFull("control port lost")
}

// echoTimeout is short: an automatic echo holds the command lock while it waits.
const echoTimeout = 500 * time.Millisecond

// runEchoResponder answers every frame from a loop=ctrl session with the number
// it carried. loop=link ports are skipped: the firmware refuses pt.echo for them.
func (s *Server) runEchoResponder(b *ptboard.Board) func() {
	events, stop := b.Subscribe(256)
	done := make(chan struct{})

	go func() {
		defer close(done)
		for ev := range events {
			if ev.Kind != ptproto.LineFrame || ev.Frame.Port == "" {
				continue
			}
			s.mu.Lock()
			cmd, answer := s.caps.EchoCommand(ev.Frame)
			s.mu.Unlock()
			if !answer {
				continue
			}

			_, err := b.Send(cmd, ptboard.ExpectOne, echoTimeout)

			s.mu.Lock()
			if err != nil {
				// Latest note only: a dead loop would repeat it every frame.
				s.echoNote = err.Error()
			} else {
				s.echoNote = ""
			}
			s.mu.Unlock()
		}
	}()

	return func() {
		stop()
		<-done
	}
}

func (s *Server) disconnect() {
	// First: the timed run's deadman renewal must not outlive the port, and
	// stopping it now releases the outputs while the port is still open.
	s.stopTimedRun(m("go.reason.disconnected"))
	s.stopFull("disconnected")
	s.stopLib()

	// The far ends belong to this board connection.
	s.unbindAllLinks()

	s.mu.Lock()
	b := s.board
	stopEcho := s.echoStop
	s.board = nil
	s.ctrlRW = nil
	s.echoStop = nil
	s.portNam = ""
	s.uid, s.knxTx = "", ""
	s.caps = ptproto.Caps{}
	s.capsErr = msg{}
	s.linkErr = msg{}
	s.echoNote = ""
	s.ip = boardIP{}
	s.mu.Unlock()

	// The responder goes down before the port, so it is never mid-send on a closed board.
	if stopEcho != nil {
		stopEcho()
	}
	if b != nil {
		_ = b.Close()
	}
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	s.disconnect()
	writeJSON(w, 200, s.stateJSON())
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Cmd string `json:"cmd"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Cmd == "" {
		writeErr(w, 400, m("go.cmd.empty"))
		return
	}

	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	if b == nil {
		writeErr(w, 409, m("go.cmd.no_board"))
		return
	}

	lines, err := b.Send(body.Cmd, ptboard.ExpectFor(body.Cmd), ptboard.TimeoutFor(body.Cmd))

	// Only once the board took it: a refused session gets no peer traffic.
	if err == nil {
		s.applyLinkMode(body.Cmd)
	}

	resp := map[string]any{"cmd": body.Cmd, "lines": lines}
	if err != nil {
		var refused *ptboard.RefusedError
		if ok := asRefused(err, &refused); ok {
			// The board's own words: they say which parameter was wrong.
			resp["refused"] = refused.Reason
		} else {
			resp["error"] = err.Error()
		}
	}

	// Any command can change what a port reports, so re-reading is cheaper
	// than tracking which ones do.
	if err == nil || resp["refused"] != nil {
		if caps, cerr := b.Caps(); cerr == nil {
			s.mu.Lock()
			s.caps = caps
			s.mu.Unlock()
		}
	}
	resp["state"] = s.stateJSON()
	writeJSON(w, 200, resp)
}

// handleEvents streams every line from the board as Server-Sent Events.
//
// SSE, not WebSocket: the standard library has it, so the build stays
// dependency-free (DECISIONS.md 15).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, m("go.events.no_stream"))
		return
	}

	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	if b == nil {
		writeErr(w, 409, m("go.cmd.no_board"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(200)

	events, stop := b.Subscribe(1024)
	defer stop()

	// The panel's own lines, merged here and labelled apart from the board's.
	panelEvents, panelBacklog, stopPanel := s.subscribePanel(256)
	defer stopPanel()

	// The commands the panel sends, word for word (PORTTOOL-FLOW.md C.3.6 「研发测试」).
	// Drained before each board line to keep a command ahead of its reply; a full
	// buffer drops, never blocks Send.
	sent := make(chan panelEvent, 256)
	unwatch := b.WatchSent(func(cmd string, at time.Time) {
		select {
		case sent <- panelEvent{Line: "> " + cmd, At: at}:
		default:
		}
	})
	defer unwatch()
	drainSent := func() bool {
		for {
			select {
			case ev := <-sent:
				if !sendTxEvent(w, flusher, ev) {
					return false
				}
			default:
				return true
			}
		}
	}

	// What happened before this page opened.
	for _, ev := range b.Backlog() {
		if !sendEvent(w, flusher, ev) {
			return
		}
	}
	for _, ev := range panelBacklog {
		if !sendPanelEvent(w, flusher, ev) {
			return
		}
	}

	// A comment line every so often keeps the connection from being closed as
	// idle when no session is running and the board is silent.
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			if !drainSent() || !sendEvent(w, flusher, ev) {
				return
			}
		case ev := <-sent:
			if !sendTxEvent(w, flusher, ev) {
				return
			}
		case ev, ok := <-panelEvents:
			if !ok {
				return
			}
			if !sendPanelEvent(w, flusher, ev) {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func sendEvent(w http.ResponseWriter, flusher http.Flusher, ev ptboard.Event) bool {
	payload := map[string]any{
		"seq":  ev.Seq,
		"kind": ev.Kind.String(),
		"line": ev.Line,
		"at":   ev.At.Format("15:04:05.000"),
	}
	if ev.Kind == ptproto.LineFrame && ev.Frame.Port != "" {
		fields := map[string]string{}
		for _, p := range ev.Frame.Fields {
			fields[p.Key] = p.Value
		}
		payload["port"] = ev.Frame.Port
		payload["tick"] = ev.Frame.Tick
		payload["fields"] = fields
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// sendTxEvent writes one command the panel sent the board, kind "tx" like a
// command typed into the box.
func sendTxEvent(w http.ResponseWriter, flusher http.Flusher, ev panelEvent) bool {
	b, err := json.Marshal(map[string]any{"kind": "tx", "line": ev.Line, "at": ev.At.Format("15:04:05.000")})
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// sendPanelEvent writes one line the panel produced. Marked kind "panel" so
// the log pane can colour and filter it apart from anything the board said.
func sendPanelEvent(w http.ResponseWriter, flusher http.Flusher, ev panelEvent) bool {
	payload := map[string]any{
		"kind": "panel",
		"line": ev.Line,
		"at":   ev.At.Format("15:04:05.000"),
	}
	if ev.Msg != nil {
		payload["msg"], payload["alert"] = *ev.Msg, ev.Msg.alert()
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func asRefused(err error, target **ptboard.RefusedError) bool {
	if r, ok := err.(*ptboard.RefusedError); ok {
		*target = r
		return true
	}
	return false
}

// PanelPort is the panel's preferred loopback port (decision 118).
const PanelPort = 65432

// Serve binds the panel to every network interface so another computer on the
// same LAN can reach it (the LAN-access decision; it reverses the loopback-only
// choice of decision 118). On Windows the firewall asks once on first start. A
// test instance (decision 214) is the exception: it keeps to 127.0.0.1 only,
// joins no single-instance lock, writes no address record, and refuses all real
// bench hardware.
func Serve(open bool, version string, testInstance bool) int {
	// Each ST-Link's SWD clock, recorded by its serial number beside the rest
	// of this panel's state (src/stlink freq.go).
	stlink.RecordFile = filepath.Join(dataDir(), "stlink_swd.json")
	isTestInstance = testInstance
	if !testInstance {
		// The simulated world is for the test instance only (decision 229).
		_ = os.Unsetenv(simboard.WorldEnv)
	}
	if testInstance {
		// A test instance must never write a person's stations.json etc.: it
		// refuses to start without its own data directory (decision 214).
		if !hasOwnDataDir() {
			fmt.Println("--test-instance needs its own data directory: pass --data-dir DIR or set PORTTOOL_DATA_DIR.")
			return 2
		}
		blockRealHardware()
	} else {
		// One panel per machine (decision 214). A second start serves nothing and
		// touches no serial port or settings file: it points at the panel already
		// running, opens a browser there unless asked not to, and leaves with a
		// non-zero code so a script that launched it notices.
		release, other, held := acquireSingleton()
		if !held {
			fmt.Println("PortTool is already running on this machine; this second one will not start.")
			if other != "" {
				fmt.Printf("The panel already running is at %s\n", other)
				if open {
					openBrowser(other)
				}
			} else {
				fmt.Println("Find the PortTool window that is already open and use it.")
			}
			return 3
		}
		defer release()
	}

	st := &Stations{New: func(int) *Server {
		s := New()
		s.Version = version
		s.MatchPorts, s.MatchOpen = serialx.List, func(name string, baud int) (io.ReadWriteCloser, error) { return serialx.Open(name, baud) }
		return s
	}}
	st.Load()
	defer st.Close()
	// Runs whatever page is open; on again if it was on at the last close (C.3.9).
	st.USB = NewUSBRun(st)
	st.USB.Resume()
	defer st.USB.Close()

	// Bind every interface for LAN access; loopback only for a test instance. A
	// fixed port keeps bookmarks working; any free port if it is taken (decision
	// 118, now on 0.0.0.0).
	// A test instance never takes the fixed port: 127.0.0.1:65432 beside a
	// normal panel on 0.0.0.0:65432 would answer this computer's browser in
	// its place.
	host := listenHost(testInstance)
	first := PanelPort
	if testInstance {
		first = 0
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, first))
	if err != nil {
		ln, err = net.Listen("tcp", host+":0")
	}
	if err != nil {
		fmt.Printf("Could not start the server: %v\n", err)
		return 1
	}
	port := ln.Addr().(*net.TCPAddr).Port
	// The browser and the single-instance record always use loopback; the
	// address list the page and console show adds every LAN IPv4 (not for a
	// test instance, which stays loopback-only).
	localURL := LocalURL(port)
	panelAddrList = panelURLs(port, testInstance)
	if !testInstance {
		// Record where this panel listens so a second start can point a browser at
		// it (decision 214); the record goes when this panel exits cleanly.
		recordPanelAddr(localURL)
		defer clearPanelAddr()
	}

	if testInstance {
		fmt.Printf("TEST INSTANCE  PortTool %s  %s  pid %d\n", version, time.Now().Format("2006-01-02 15:04:05"), osGetpid())
		fmt.Printf("  address  %s\n", localURL)
		fmt.Printf("  data dir %s\n", dataDir())
		fmt.Println("  refuses real serial ports and ST-Link; opens only sim and tcp boards")
	} else {
		fmt.Printf("PortTool %s\n", version)
		for i, u := range panelAddrList {
			if i == 0 {
				fmt.Printf("Panel (this computer): %s\n", u)
			} else {
				fmt.Printf("Panel (other computers on the LAN): %s\n", u)
			}
		}
		fmt.Println("Anyone on this network can open the panel and operate the board; there is no login.")
	}
	fmt.Println("Leave this window open. Close it to stop the panel.")

	if open {
		openBrowser(localURL)
	}

	// The criteria plan follows the test template in use (decision 241).
	applyTemplatePlan()
	mux := http.NewServeMux()
	mux.Handle("/", st.Handler())
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	// Quitting waits until no ST-Link is mid-command (decision 232): a process
	// killed while it talks to a probe leaves the probe stuck until it is
	// unplugged. Ctrl+C and closing the console window (SIGTERM on Windows,
	// about 5 s) wait briefly; POST /api/quit from this computer waits for a
	// flash to finish too. The board's sessions stop by their deadman.
	quitting := make(chan time.Duration, 1)
	mux.HandleFunc("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if r.Method != http.MethodPost || !net.ParseIP(host).IsLoopback() {
			http.Error(w, "only POST from this computer", http.StatusForbidden)
			return
		}
		writeJSON(w, 200, map[string]any{"quitting": true})
		select {
		case quitting <- 90 * time.Second:
		default:
		}
	})
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		wait := 4 * time.Second
		select {
		case <-sigs:
		case wait = <-quitting:
		}
		fmt.Println("Stopping: waiting for the ST-Link to be free ...")
		if !stlinkusb.LockWithin(wait) {
			fmt.Println("The ST-Link was still busy; stopping anyway.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Printf("Server stopped: %v\n", err)
		return 1
	}
	return 0
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		// Not fatal: the address is printed above, so a person can paste it.
		fmt.Printf("Could not open a browser (%v). Open the address above yourself.\n", err)
	}
}
