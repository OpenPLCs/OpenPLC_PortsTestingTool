package ptpanel

// When the control port stops answering (no reply for hangAfter, the page's
// 没应答), the registered ST-Link looks at the chip: is the board running with
// only RS232 down, stopped in a fault, locked up, or halted by a debugger?
// Decision 262, $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.6 「连接区」.
//
// The look is read-only towards the core (stlinkusb.ReadCore: SWD hotplug, no
// reset, no halt, PC from DWT_PCSR) and never waits for the probes: a flash or
// a detection holding them makes it try again on a later poll. Not on the
// simulated board without a probe.

import (
	"errors"
	"fmt"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/simboard"
	"PortTool/src/stlinkusb"
)

// hangAfter is how long the control port must be silent before the ST-Link is
// asked: the same 5 s after which the page says 没应答 (decision 224).
const hangAfter = 5 * time.Second

// hangEvery is how often the look is repeated while the port stays silent.
const hangEvery = 15 * time.Second

// readCore reads the core behind a probe; tests replace it.
var readCore = stlinkusb.ReadCore

type hangState struct {
	board  *ptboard.Board // the connection the look was for
	busy   bool
	at     time.Time // when the last look ended
	word   string    // run | fault | halted | noread
	fault  string    // HardFault, Lockup, ...
	pc     uint32
	core   stlinkusb.CoreState
	detail msg
}

// maybeCheckHang starts a look when the connected board has been silent for
// hangAfter and no fresh look exists. Called from the connection poll.
func (s *Server) maybeCheckHang() {
	s.mu.Lock()
	b, sn, port := s.board, s.STLinkSN, s.portNam
	s.mu.Unlock()
	if b == nil || sn == "" {
		return
	}
	_, fake := fakeProbeBySN(sn)
	if !fake && (s.simBoard.Load() || simboard.IsSim(port)) {
		return
	}
	c := &s.conn
	c.mu.Lock()
	if c.answeredBoard != b || time.Since(c.answered) < hangAfter || c.hang.busy ||
		(c.hang.board == b && c.hang.at.After(c.answered) && time.Since(c.hang.at) < hangEvery) {
		c.mu.Unlock()
		return
	}
	if c.hang.board != b || !c.hang.at.After(c.answered) {
		c.hang = hangState{board: b}
	}
	c.hang.busy = true
	c.mu.Unlock()
	go s.checkHang(b, sn)
}

func (s *Server) checkHang(b *ptboard.Board, sn string) {
	var (
		cs  stlinkusb.CoreState
		err error
	)
	if fp, ok := fakeProbeBySN(sn); ok {
		cs, err = fakeCore(fp)
	} else {
		cs, err = readCore(sn)
	}
	c := &s.conn
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hang.busy = false
	if errors.Is(err, stlinkusb.ErrBusy) {
		return // a flash or a detection has the probes: ask again next poll
	}
	h := hangState{board: b, at: time.Now(), core: cs}
	switch {
	case err != nil:
		h.word, h.detail = "noread", msgOf(err)
	case cs.Halted:
		h.word, h.pc = "halted", cs.PC()
	case cs.Fault() != "":
		h.word, h.fault, h.pc = "fault", cs.Fault(), cs.PC()
	default:
		h.word, h.pc = "run", cs.PC()
	}
	c.hang = h
	if h.word != c.hangSaid {
		c.hangSaid = h.word
		pc := ""
		if h.pc != 0 {
			pc = fmt.Sprintf("0x%08X", h.pc)
		}
		go s.say(m(hangLogKey[h.word], "fault", h.fault, "pc", pc, "regs", hangRegs(h), "detail", h.detail))
	}
}

// hangLogKey is the log line for each word.
var hangLogKey = map[string]string{
	"run":    "go.conn.hang_log.run",
	"fault":  "go.conn.hang_log.fault",
	"halted": "go.conn.hang_log.halted",
	"noread": "go.conn.hang_log.noread",
}

// fakeCore is the look through a test instance's fake probe: the simulated
// board is running whenever the world has it powered.
func fakeCore(fp fakeProbe) (stlinkusb.CoreState, error) {
	if fp.Hang {
		return stlinkusb.CoreState{}, errors.New("fake probe: the probe does not answer (test)")
	}
	if !fp.OnBoard || fp.Volts < stlinkusb.PoweredVolts {
		return stlinkusb.CoreState{SN: fp.SN}, errors.New("fake probe: no board behind it (test)")
	}
	return stlinkusb.CoreState{SN: fp.SN, Powered: true, Volts: fp.Volts, Retiring: true,
		PCs: []uint32{0x08040100, 0x08040220, 0x08040100, 0x08041000}}, nil
}

// hangRegs is the raw reading for the "?" and the log: protocol facts, shown
// as they are.
func hangRegs(h hangState) string {
	cs := h.core
	if h.word == "noread" {
		return ""
	}
	pcs := ""
	for i, pc := range cs.PCs {
		if i > 0 {
			pcs += " "
		}
		pcs += fmt.Sprintf("0x%08X", pc)
	}
	return fmt.Sprintf("DHCSR=0x%08X VECTACTIVE=%d CFSR=0x%08X HFSR=0x%08X PC=%s", cs.DHCSR, cs.Vect, cs.CFSR, cs.HFSR, pcs)
}

// hangJSONLocked is the look for the connection zone, nil while the board
// answers or no look applies. Called with s.conn.mu held.
func (c *connState) hangJSONLocked(b *ptboard.Board) any {
	h := c.hang
	if b == nil || h.board != b || c.answeredBoard != b || time.Since(c.answered) < hangAfter {
		return nil
	}
	if !h.at.After(c.answered) {
		if h.busy {
			return map[string]any{"word": "checking"}
		}
		return nil
	}
	pc := ""
	if h.pc != 0 {
		pc = fmt.Sprintf("0x%08X", h.pc)
	}
	return map[string]any{"word": h.word, "fault": h.fault, "pc": pc, "regs": hangRegs(h), "detail": h.detail}
}
