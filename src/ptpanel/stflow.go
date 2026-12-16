package ptpanel

// ST-Link-first flow (decision 218, PORTTOOL-FLOW.md C.3.5): the person picks an
// ST-Link, and this PortTool reads the chip behind it, decides whether it carries
// a usable fixture firmware, and then either offers to flash the latest fixture
// through THAT ST-Link only, or finds the board's control port by UID and
// switches every matching connection to that board.
//
// What the user asked for (2026-12-07): 「我会先选中对应的stlink，然后程序自己查出来
// 上面是否有工装固件，如果没有或者不能用就提示我烧录最新的。如果能用，就将其他配套的
// 接口都切换到我选中的板子上」.
//
// The pure decisions (decideSelect, guardMismatch, matchControlPort, stlinkForUID)
// are kept apart from the hardware so they can be unit-tested on fakes.

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"PortTool/src/simboard"
	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

// ---- the per-station detection cache (decision 218/219) ----
//
// Detection is an EVENT, not a loop: PortTool reads the chip behind the
// registered ST-Link only on select, right after a flash, when the board behind
// the probe changes (a different chip UID, or unpowered -> powered), and on an
// explicit 「重新检测」. The result is cached per station; nothing re-reads the
// chip on a timer. While a detection runs the UI says 「正在读芯片上的固件…」;
// otherwise it shows the cached result (shipped version / needflash with the
// reason and the flash button / flashed notice) steadily.

// stDetect is one station's cached ST-Link detection.
type stDetect struct {
	Running  bool                   // a detection is in flight
	SN       string                 // the probe the cache is about
	Powered  bool                   // the board behind it had power
	UID      string                 // the chip UID read
	Class    stlinkusb.FixtureClass // what the flash classified as
	State    string                 // ""/"unpowered"/"needflash"/"switched"
	Reason   string                 // the needflash reason
	Port     string                 // the control port, when switched
	Why      msg                    // the needflash message for step 2's "?"
	At       time.Time              // when the cache was last filled
	FlashErr msg                    // the last flash's failure, kept until the next flash
	done     bool                   // a detection has completed at least once
}

// detectRuns counts detection events that actually read the chip, for the
// test-only counter the browser checks sample (decision 219). Package-wide so a
// test instance can prove the chip is read once per event, not on a timer.
var detectRuns int64

// detView returns a copy of the cache under its lock.
func (s *Server) detView() stDetect {
	s.detMu.Lock()
	defer s.detMu.Unlock()
	return s.det
}

// detSet mutates the cache under its lock.
func (s *Server) detSet(f func(d *stDetect)) {
	s.detMu.Lock()
	f(&s.det)
	s.detMu.Unlock()
}

// detectJSON is the cached detection for the page's poll (/api/conn, station 1).
// nil when no probe is registered. While Running is true the page shows
// 「正在读芯片上的固件…」; otherwise the cached result. On a test instance it
// carries the detection count so a browser check can prove it stays 1 (decision 219).
func (s *Server) detectJSON() any {
	s.mu.Lock()
	sn := s.STLinkSN
	s.mu.Unlock()
	if sn == "" {
		return nil
	}
	d := s.detView()
	out := map[string]any{
		"running": d.Running,
		"sn":      d.SN,
		"state":   d.State,
		"uid":     d.UID,
		"class":   string(d.Class),
		"powered": d.Powered,
		"reason":  d.Reason,
		"port":    d.Port,
		"why":     d.Why,
		"done":    d.done,
	}
	if d.FlashErr.Key != "" {
		out["flash_err"] = d.FlashErr
	}
	if isTestInstance {
		out["runs"] = atomic.LoadInt64(&detectRuns)
	}
	return out
}

// ---- pure decisions ----

// guardMismatch reports whether the registered ST-Link and the control-port board
// are known to be different boards: both UIDs are known and they differ. While
// true, every ST-Link write (flash, factory reset) is refused with 「不是同一块板」;
// the LED blink stays allowed, since that is how a person finds the board.
func guardMismatch(stlinkUID, controlUID string) bool {
	if stlinkUID == "" || controlUID == "" {
		return false
	}
	return !strings.EqualFold(stlinkUID, controlUID)
}

// matchControlPort picks the candidate port whose fixture pt.id UID equals want.
// probe returns the UID a port answered with ("" for none/not a fixture). It is
// pure over probe so tests pass fakes and never open a real port.
func matchControlPort(want string, cands []string, probe func(port string) string) (string, bool) {
	if want == "" {
		return "", false
	}
	for _, c := range cands {
		if strings.EqualFold(probe(c), want) {
			return c, true
		}
	}
	return "", false
}

// stlinkForUID returns the serial of the plugged-in ST-Link whose chip UID equals
// uid, "" if none. Choosing a control port by hand uses it to select the matching
// probe (decision 218).
func stlinkForUID(uid string, probes []stlink.Probe) string {
	if uid == "" {
		return ""
	}
	for _, p := range probes {
		if p.Target != "" && strings.EqualFold(p.Target, uid) {
			return p.SN
		}
	}
	return ""
}

// selectOutcome is the decision for selecting an ST-Link.
type selectOutcome struct {
	State  string // "unpowered" / "switched" / "needflash"
	Port   string // the control port, when switched
	UID    string // the chip UID
	Class  stlinkusb.FixtureClass
	Reason string // why flashing is offered: the class, or "no_control"
}

// decideSelect is the whole ST-Link-first decision as one pure function. Not
// powered stops first. Then RS232 (decision 225, user 2026-12-09: 「第一步检测
// stlink，成功以后，检测 rs232」): a control port that answers pt.id with this
// UID is used, whatever fixture version runs there - the version is the
// header's business, not a gate. No such port: the shipped fixture on the chip
// means the wiring is missing (shipped); anything else offers the flash.
func decideSelect(powered bool, uid string, class stlinkusb.FixtureClass, controlPort string) selectOutcome {
	if !powered {
		return selectOutcome{State: "unpowered"}
	}
	if controlPort != "" {
		return selectOutcome{State: "switched", Port: controlPort, UID: uid, Class: class}
	}
	// The chip carries the shipped fixture: step 2 (固件) is done. Whether a
	// control port answers is step 3's business, not a reason to flash (it used
	// to say needflash here while the RS232 was still connecting, so step 2
	// showed a failure first and the version only later).
	if class == stlinkusb.ClassShipped {
		return selectOutcome{State: "shipped", UID: uid, Class: class}
	}
	return selectOutcome{State: "needflash", UID: uid, Class: class, Reason: string(class)}
}

// ---- shipped fixture image ----

// shippedFixtureSegment is the fixture image this PortTool ships, as the bytes of
// the main flash region at FlashBase (to compare a chip against), plus its
// version. "" when no image is found (a bare development build).
func shippedFixtureSegment() ([]byte, string) {
	path, ver := fixtureImage()
	if path == "" {
		return nil, ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ver
	}
	seg, err := stlinkusb.PrimarySegment(data, stlinkusb.FlashBase, stlinkusb.FlashSize)
	if err != nil {
		return nil, ver
	}
	return seg, ver
}

// detectFixture reads the chip behind one ST-Link and classifies its flash.
// Tests replace it so they never touch a real probe.
var detectFixture = func(sn string, shipped []byte) (stlinkusb.DetectResult, error) {
	return stlinkusb.Detect(sn, shipped)
}

// ---- the test-only fake probe source (decision 214) ----

// fakeProbe is one probe described by PORTTOOL_FAKE_STLINK; see fakeProbes.
type fakeProbe struct {
	SN      string
	UID     string
	Volts   float64
	Class   stlinkusb.FixtureClass
	BOR     int  // the fake board's current BOR_LEV (0..3); default 3 (already set)
	BORFail bool // model a board whose BOR cannot be set, for the failure word
	// From the simulated world (decision 229):
	OnBoard   bool // wired to the simulated board; flashing it rewrites the world
	FlashFail bool // flashing through it fails
	Hang      bool // the probe itself does not answer (stuck mid-command, decision 232)
}

// worldProbes is the fake probe source when the simulated world is on (decision
// 229): the plugged-in probes, the ones on the board following its power, UID
// and firmware. ok is true even with none plugged in - the world has no ST-Link
// then, and the real ones must not be read.
func worldProbes() ([]fakeProbe, bool) {
	w, ok := simboard.ReadWorld()
	if !ok {
		return nil, false
	}
	_, shippedVer := fixtureImage()
	out := []fakeProbe{}
	for _, p := range w.Probes {
		if p.SN == "" || !p.IsPlugged() {
			continue
		}
		fp := fakeProbe{SN: p.SN, Volts: 3.3, Class: stlinkusb.ClassShipped, BOR: 3,
			BORFail: p.BORFail, FlashFail: p.FlashFail, Hang: p.Hang}
		if p.BOR != nil {
			fp.BOR = *p.BOR
		}
		if p.On == "board" {
			fp.OnBoard = true
			b := w.Board
			if !b.Powered() {
				fp.Volts = 0
			} else {
				fp.UID = b.BoardUID()
				switch {
				case b.FW == simboard.FWNone:
					fp.Class = stlinkusb.ClassBlank
				case b.FW != "" && b.FW != shippedVer:
					fp.Class = stlinkusb.ClassOtherVersion
				}
			}
		} else {
			fp.UID = strings.ToUpper(p.UID)
			if p.Volts != nil {
				fp.Volts = *p.Volts
			}
			if p.Class != "" {
				fp.Class = stlinkusb.FixtureClass(p.Class)
			}
		}
		out = append(out, fp)
	}
	return out, true
}

// fakeProbes parses PORTTOOL_FAKE_STLINK, a test-only source so the test instance
// (decision 214) can present ST-Links without any real hardware, for the browser
// tests. It is honoured only on a test instance. Format (one probe per ';'):
//
//	sn=FAKE1,uid=00FACADE00FACADE00FACADE,volts=3.3,class=shipped,bor=0
//
// volts below PoweredVolts means not powered; uid "" also means nothing to read.
// class is one of stlinkusb's FixtureClass values; default "shipped" when powered.
// bor is the fake board's current BOR_LEV 0..3 (default 3); borfail=1 models a
// board whose BOR cannot be set, so the failure word 「BOR 没设上」 can be checked.
func fakeProbes() ([]fakeProbe, bool) {
	if !isTestInstance {
		return nil, false
	}
	if fps, ok := worldProbes(); ok {
		return fps, true
	}
	spec := os.Getenv("PORTTOOL_FAKE_STLINK")
	if strings.TrimSpace(spec) == "" {
		return nil, false
	}
	var out []fakeProbe
	for _, part := range strings.Split(spec, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		fp := fakeProbe{Volts: 3.3, Class: stlinkusb.ClassShipped, BOR: 3}
		for _, kv := range strings.Split(part, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
			switch strings.TrimSpace(k) {
			case "sn":
				fp.SN = strings.TrimSpace(v)
			case "uid":
				fp.UID = strings.ToUpper(strings.TrimSpace(v))
			case "volts":
				fp.Volts, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
			case "class":
				fp.Class = stlinkusb.FixtureClass(strings.TrimSpace(v))
			case "bor":
				fp.BOR, _ = strconv.Atoi(strings.TrimSpace(v))
			case "borfail":
				fp.BORFail = strings.TrimSpace(v) == "1"
			}
		}
		if fp.SN != "" {
			out = append(out, fp)
		}
	}
	return out, len(out) > 0
}

// fakeProbeList turns the fake spec into probe rows for the connection zone.
func fakeProbeList() ([]stlink.Probe, bool) {
	fps, ok := fakeProbes()
	if !ok {
		return nil, false
	}
	out := make([]stlink.Probe, len(fps))
	for i, fp := range fps {
		out[i] = stlink.Probe{SN: fp.SN, FW: "FAKE", Board: "ST-Link",
			Target: fp.UID, Volts: fp.Volts, Powered: fp.Volts > stlinkusb.PoweredVolts}
		if fp.Hang {
			out[i] = stlink.Probe{SN: fp.SN, Board: "ST-Link", NoAnswer: true,
				TargetErr: "USB transfer failed: The semaphore timeout period has expired. (simulated)"}
		}
	}
	return out, true
}

// fakeFlash "flashes" through a fake probe (decision 229): one on the simulated
// board takes the shipped firmware after about 2 s and boots it; a probe that
// loses data fails as STM32_Programmer_CLI does on a verify error.
func fakeFlash(fp fakeProbe, shipped string) error {
	time.Sleep(2 * time.Second)
	if fp.FlashFail {
		return fmt.Errorf("Error: Download verification failed (simulated ST-Link %s)", fp.SN)
	}
	if !fp.OnBoard {
		return fmt.Errorf("simulated ST-Link %s is not on the simulated board", fp.SN)
	}
	return simboard.UpdateWorld(func(w *simboard.World) { w.Board.FW = "" })
}

func fakeProbeBySN(sn string) (fakeProbe, bool) {
	fps, ok := fakeProbes()
	if !ok {
		return fakeProbe{}, false
	}
	for _, fp := range fps {
		if fp.SN == sn {
			return fp, true
		}
	}
	return fakeProbe{}, false
}

// ---- server-side glue ----

// stlinkChipUID returns the UID the registered ST-Link read off its chip from the
// last probe listing, "" when none / not powered / not read.
func (s *Server) stlinkChipUID() string {
	s.mu.Lock()
	sn := s.STLinkSN
	s.mu.Unlock()
	if sn == "" {
		return ""
	}
	s.conn.mu.Lock()
	defer s.conn.mu.Unlock()
	for _, p := range s.conn.probe.probes {
		if p.SN == sn {
			return p.Target
		}
	}
	return ""
}

// stlinkGuard reports whether the registered ST-Link and the connected control
// port are known to be different boards, with both UIDs for the "?" detail.
func (s *Server) stlinkGuard() (mismatch bool, stUID, ctlUID string) {
	stUID = s.stlinkChipUID()
	ctlUID = s.uidNow()
	return guardMismatch(stUID, ctlUID), stUID, ctlUID
}

// findControlByUID asks pt.id on every candidate port (the simulated board first,
// then this PC's serial candidates, in-use ports skipped) and returns the one
// whose fixture UID equals uid. Reuses the line station's probeID machinery.
func (st *Stations) findControlByUID(uid string) string {
	st.mu.Lock()
	x := st.list[1]
	st.mu.Unlock()
	if x == nil || uid == "" {
		return ""
	}
	cands := []string{"sim"}
	if ser, _, _, err := x.srv.candidatePorts(""); err == nil {
		cands = append(cands, ser...)
	}
	return pickControlPort(uid, cands, x.line)
}

// pickControlPort is findControlByUID's loop, split out for the test fake.
func pickControlPort(uid string, cands []string, ln *lineStation) string {
	port, _ := matchControlPort(uid, cands, func(port string) string {
		p := ln.probeID(port)
		if p.fixture {
			return p.uid
		}
		return ""
	})
	return port
}

// handleStlinkSelect is the ST-Link-first entry (decision 218/219): register the
// chosen probe for station 1 and ANSWER AT ONCE with the registration and the
// cached probe facts, so the column shows the choice on the next poll (within a
// second) instead of waiting out the chip read, the BOR write and the
// control-port search. That slow part is a detection EVENT that runs in the
// background (runDetection) and updates the station's state the 1-s poll shows:
// step 2 「正在读…」 then the result, the control port switched when the chip
// carries the shipped fixture. The LED blink follows the detection in the same
// job (blinking holds the probe 8 s, so it must not come first). Before the fix
// this handler did all of that inline and the reply, and thus the column, lagged
// by about 2 s (user 2026-12-07: 「关闭窗口，接线的那个位置还是未登记，然后等很
// 久才会显示我选的 stlink」).
func (st *Stations) handleStlinkSelect(w http.ResponseWriter, r *http.Request) {
	b, ok := readStationBody(w, r)
	if !ok {
		return
	}
	sn := ""
	if b.SN != nil {
		sn = strings.TrimSpace(*b.SN)
	}
	if sn == "" {
		writeErr(w, 400, m("go.conn.stlink_blink_nosn"))
		return
	}
	st.mu.Lock()
	x := st.list[1]
	st.mu.Unlock()
	if x == nil {
		writeErr(w, 404, m("go.station.none", "n", 1))
		return
	}
	// Register the probe for station 1.
	x.srv.mu.Lock()
	x.srv.STLinkSN = sn
	x.srv.mu.Unlock()
	x.srv.simBoard.Store(false)
	st.mu.Lock()
	st.save()
	st.mu.Unlock()

	// A new choice of ST-Link starts over: everything that belonged to the board
	// chosen before is let go - the control port (disconnected and unregistered),
	// the adapters found on it, the steps' state - and is found again for the
	// board behind this ST-Link once the detection has read it (user 2026-12-07:
	// 「选的 stlink 不能访问对应板子，所有位置都应该置空，我换了 stlink 对应的其他
	// 端口也都要换」).
	x.line.mu.Lock()
	x.line.control = ""
	x.line.mu.Unlock()
	st.mu.Lock()
	st.save()
	st.mu.Unlock()
	x.srv.Ports.ForBoard("-")
	x.line.api("POST", "/api/disconnect", nil)
	x.line.set(func(t *lineTile) { t.State, t.UID, t.FW, t.Port, t.WhyShort, t.Why = lnEmpty, "", "", "", msg{}, msg{} })

	// The cached probe facts from the last listing (fast, no hardware): powered
	// and the chip UID, so the reply already says something about the board.
	powered, uid := x.srv.probeFactsFromList(sn)
	// Mark a detection in flight and clear the old result, so the next poll shows
	// 「正在读芯片上的固件…」 right away.
	x.srv.detSet(func(d *stDetect) {
		*d = stDetect{Running: true, SN: sn, Powered: powered, UID: uid, At: time.Now()}
	})
	// The slow part runs in the background; the LED blink follows it.
	go x.line.runDetection(sn, true)

	writeJSON(w, 200, map[string]any{"ok": true, "registered": true, "sn": sn,
		"powered": powered, "uid": uid})
}

// probeFactsFromList reads the registered probe's powered state and chip UID from
// the last probe listing (conn.go keeps it fresh), without touching the probe.
// probeListed: the last listing has this probe (so its unpowered is a reading,
// not an absence).
func (s *Server) probeListed(sn string) bool {
	s.conn.mu.Lock()
	defer s.conn.mu.Unlock()
	for _, p := range s.conn.probe.probes {
		if p.SN == sn {
			return true
		}
	}
	return false
}

// probeNoAnswer: the listed probe itself did not answer (decision 232).
func (s *Server) probeNoAnswer(sn string) bool {
	s.conn.mu.Lock()
	defer s.conn.mu.Unlock()
	for _, p := range s.conn.probe.probes {
		if p.SN == sn {
			return p.NoAnswer
		}
	}
	return false
}

func (s *Server) probeFactsFromList(sn string) (powered bool, uid string) {
	s.conn.mu.Lock()
	defer s.conn.mu.Unlock()
	for _, p := range s.conn.probe.probes {
		if p.SN == sn {
			return p.Powered, p.Target
		}
	}
	return false, ""
}

// runDetection is the detection EVENT for station 1's registered probe (decision
// 218/219): read the chip, set BOR, find the control port by the chip UID, decide,
// and cache the result. It never runs on a timer; only select, a flash, a
// board-change, or an explicit re-detect start it, and only one runs at a time.
// When blink is true (an explicit select) it blinks the board's LED3 AFTER the
// read, since blinking holds the probe 8 s.
func (x *lineStation) runDetection(sn string, blink bool) {
	s := x.srv
	// Only one detection at a time; the select already set Running, but a
	// board-change or post-flash trigger has not, so guard here too.
	s.detMu.Lock()
	if s.det.Running && s.det.SN == sn && !s.det.done {
		// select just set this; keep going
	} else if s.det.Running {
		s.detMu.Unlock()
		return
	}
	s.det.Running = true
	s.det.SN = sn
	s.detMu.Unlock()

	atomic.AddInt64(&detectRuns, 1)
	powered, uid, class := x.st.probeChip(sn)
	rememberBoard(uid, seenOnSTLink)
	// Automatic BOR: set the board's brownout level to 3 if it is not already
	// (decision 218, user 2026-12-07). An explicit select retries a failed board.
	if powered {
		s.resetBORFor(uid, sn)
		s.ensureBORForProbe(sn, uid)
	}
	controlPort := ""
	// Look on RS232 for any fixture with this UID (decision 225), not only when
	// the chip read as the shipped image: an older fixture still answers pt.id,
	// and a chip read through a flaky probe must not keep the board off RS232.
	if powered && uid != "" {
		// Already connected to this very board (same UID): that port is it. The
		// search below skips ports in use, so it would miss the one we hold.
		s.mu.Lock()
		held, heldPort, heldUID := s.board != nil, s.portNam, s.uid
		s.mu.Unlock()
		if held && strings.EqualFold(heldUID, uid) {
			controlPort = heldPort
		} else {
			controlPort = x.st.findControlByUID(uid)
		}
	}
	out := decideSelect(powered, uid, class, controlPort)
	why := msg{}
	if out.State == "needflash" {
		why = m(needflashKey(out.Reason), "uid", uidTail(uid))
	}
	s.detSet(func(d *stDetect) {
		d.Running = false
		d.done = true
		d.SN = sn
		d.Powered = powered
		d.UID = uid
		d.Class = class
		d.State = out.State
		d.Reason = out.Reason
		d.Port = out.Port
		d.Why = why
		d.At = time.Now()
	})
	switch out.State {
	case "switched":
		x.mu.Lock()
		x.control = out.Port
		x.mu.Unlock()
		x.st.mu.Lock()
		x.st.save()
		x.st.mu.Unlock()
	case "needflash":
		// Drive R&D's step 2 off the same tile the big screen uses, so the flash
		// offer stays on every poll, not only in one response (decision 219).
		x.rdNeedFlash(out.Class, uid, why)
	}
	// Blink last: it holds the probe 8 s over busMu, so the read and control-port
	// search must have finished first (decision 219). Fire and forget; a failure
	// (e.g. the test instance refuses real hardware) is not the flow's problem.
	if blink {
		go func() { _, _ = stlinkusb.Blink(sn, 8) }()
	}
}

// maybeRedetect starts a detection when the board behind the registered probe has
// changed since the cache was filled: a different non-empty chip UID, or power
// came on where there was none. Called from the station loop (rdAttach) off the
// probe listing that conn.go keeps fresh; it never reads the chip itself, so it
// is cheap to call each second (decision 219).
func (x *lineStation) maybeRedetect(sn string) {
	s := x.srv
	newPowered, newUID := s.probeFactsFromList(sn)
	d := s.detView()
	if d.Running {
		return
	}
	// First sight after PortTool starts (or after the probe was registered by
	// hand): one detection, so the steps come up without a click.
	if !d.done || d.SN != sn {
		if newPowered && newUID != "" {
			go x.runDetection(sn, false)
		}
		return
	}
	// Switched off counts too: step 2 must not keep the firmware it read while
	// the board had power (decision 224).
	changed := (newUID != "" && !strings.EqualFold(newUID, d.UID)) ||
		(newPowered && !d.Powered) || (!newPowered && d.Powered && s.probeListed(sn) && time.Since(d.At) > 5*time.Second)
	if changed {
		go x.runDetection(sn, false)
	}
}

// probeChip reads the chosen probe's powered state, UID and fixture class. In the
// test instance it reads the fake probe source instead of real hardware.
func (st *Stations) probeChip(sn string) (powered bool, uid string, class stlinkusb.FixtureClass) {
	if fp, ok := fakeProbeBySN(sn); ok {
		powered = fp.Volts > stlinkusb.PoweredVolts && !fp.Hang
		if !powered {
			return false, "", stlinkusb.ClassUnpowered
		}
		return true, fp.UID, fp.Class
	}
	shipped, _ := shippedFixtureSegment()
	res, err := detectFixture(sn, shipped)
	if err != nil {
		return false, "", stlinkusb.ClassUnpowered
	}
	return res.Powered, res.UID, res.Class
}

// needflashKey maps a flash-offer reason to its message key.
func needflashKey(reason string) string {
	switch stlinkusb.FixtureClass(reason) {
	case stlinkusb.ClassBlank:
		return "go.stflow.flash_blank"
	case stlinkusb.ClassOtherVersion:
		return "go.stflow.flash_other_version"
	case stlinkusb.ClassOtherFirmware:
		return "go.stflow.flash_other_firmware"
	}
	return "go.stflow.flash_other_firmware"
}
