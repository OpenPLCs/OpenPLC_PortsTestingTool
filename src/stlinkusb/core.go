package stlinkusb

// ReadCore: is the board behind a probe running, stopped by a fault, locked up
// or halted? The panel asks when the control port stops answering (decision
// 262). Read-only towards the core: SWD hotplug, no reset, no halt; the PC is
// sampled from DWT_PCSR, which a running core updates by itself. The one write
// is DEMCR.TRCENA when it was off (DWT_PCSR reads nothing without it), put back
// before leaving.

import (
	"errors"
	"fmt"
)

// ARMv7-M debug and system registers (ARMv7-M ARM C1.6, B3.2).
const (
	demcrAddr = 0xE000EDFC
	trcena    = 1 << 24
	icsrAddr  = 0xE000ED04
	cfsrAddr  = 0xE000ED28
	hfsrAddr  = 0xE000ED2C
	pcsrAddr  = 0xE000101C // DWT_PCSR

	sSleep     = 1 << 18
	sLockup    = 1 << 19
	sRetireST  = 1 << 24 // sticky: an instruction retired since DHCSR was last read
	vectActive = 0x1FF
)

// faultRecAddr is the last-fault record the firmware keeps in SRAM4 (boot_fault.h:
// the handoff area at 0x38000000, bytes 24..31: PC, then tag/crc/kind).
const faultRecAddr = 0x38000018

// pcSamples is how many times DWT_PCSR is read: a core spinning in one place
// shows one value, a running one several.
const pcSamples = 4

// CoreState is what ReadCore saw.
type CoreState struct {
	SN       string   `json:"sn"`
	Volts    float64  `json:"volts"`
	Powered  bool     `json:"powered"`
	DHCSR    uint32   `json:"dhcsr"`
	Halted   bool     `json:"halted"` // S_HALT: a debugger stopped it
	Lockup   bool     `json:"lockup"` // S_LOCKUP: a fault inside a fault handler
	Sleeping bool     `json:"sleep"`  // S_SLEEP: in WFI/WFE at that moment
	Retiring bool     `json:"retire"` // instructions retired between two DHCSR reads
	Vect     int      `json:"vect"`   // ICSR.VECTACTIVE: 0 thread mode, 3 HardFault, ...
	CFSR     uint32   `json:"cfsr"`
	HFSR     uint32   `json:"hfsr"`
	PCs      []uint32 `json:"pcs,omitempty"`
	// FaultKind / FaultPC: the firmware's own fault record (boot_fault.h),
	// read only while a fault handler is active (before that SRAM4 may be
	// unwritten and raise ECC errors).
	FaultKind int    `json:"fault_kind,omitempty"`
	FaultPC   uint32 `json:"fault_pc,omitempty"`
}

// Fault names the fault the core sits in ("" when none): from VECTACTIVE, or
// "Lockup".
func (c CoreState) Fault() string {
	if c.Lockup {
		return "Lockup"
	}
	switch c.Vect {
	case 3:
		return "HardFault"
	case 4:
		return "MemManage"
	case 5:
		return "BusFault"
	case 6:
		return "UsageFault"
	}
	return ""
}

// PC is the best PC to show: the stacked PC of the fault record when there is
// one, else the last DWT sample, 0 when none.
func (c CoreState) PC() uint32 {
	if c.FaultPC != 0 {
		return c.FaultPC
	}
	for i := len(c.PCs) - 1; i >= 0; i-- {
		if c.PCs[i] != 0 && c.PCs[i] != 0xFFFFFFFF {
			return c.PCs[i]
		}
	}
	return 0
}

// ErrBusy: another operation of this process holds the probes (a flash, a
// detection); the caller tries again later rather than waiting behind it.
var ErrBusy = errors.New("the ST-Link is busy with another operation")

// ReadCore opens the probe with serial sn and reads the core's state. It never
// waits for the probes: when another operation holds them it returns ErrBusy,
// so a flash is never delayed by it. The test instance refuses it (RefuseReal).
func ReadCore(sn string) (CoreState, error) {
	if !busMu.TryLock() {
		return CoreState{}, ErrBusy
	}
	defer busMu.Unlock()
	if RefuseReal {
		return CoreState{}, errRefused
	}
	ops, err := openers()
	if err != nil {
		return CoreState{}, err
	}
	for _, open := range ops {
		t, err := open()
		if err != nil {
			continue
		}
		got, serr := t.Serial()
		if serr != nil || got != sn {
			_ = t.Close()
			continue
		}
		s := &session{t: t}
		c := CoreState{SN: sn}
		v, verr := s.voltage()
		if verr != nil {
			_ = t.Close()
			return c, verr
		}
		c.Volts, c.Powered = v, v > PoweredVolts
		if !c.Powered {
			_ = t.Close()
			return c, fmt.Errorf("the board behind ST-Link %s has no power (%.2f V)", sn, v)
		}
		if err := s.enterSWD(); err != nil {
			_ = t.Close()
			return c, err
		}
		err = coreOn(s, &c)
		s.exitDebug()
		_ = t.Close()
		return c, err
	}
	return CoreState{}, fmt.Errorf("no ST-Link with serial %s", sn)
}

// coreOn reads the registers over an entered debug session.
func coreOn(s *session, c *CoreState) error {
	// Read twice: the first read clears S_RETIRE_ST, so the second one's bit
	// says whether the core retired instructions in between.
	if _, err := s.read32(dhcsrAddr); err != nil {
		return err
	}
	d2, err := s.read32(dhcsrAddr)
	if err != nil {
		return err
	}
	c.DHCSR = d2
	c.Halted = d2&sHalt != 0
	c.Lockup = d2&sLockup != 0
	c.Sleeping = d2&sSleep != 0
	c.Retiring = d2&sRetireST != 0
	icsr, err := s.read32(icsrAddr)
	if err != nil {
		return err
	}
	c.Vect = int(icsr & vectActive)
	if c.CFSR, err = s.read32(cfsrAddr); err != nil {
		return err
	}
	if c.HFSR, err = s.read32(hfsrAddr); err != nil {
		return err
	}
	if !c.Halted {
		demcr, err := s.read32(demcrAddr)
		if err != nil {
			return err
		}
		if demcr&trcena == 0 {
			if err := s.write32(demcrAddr, demcr|trcena); err != nil {
				return err
			}
			defer func() { _ = s.write32(demcrAddr, demcr) }()
		}
		for i := 0; i < pcSamples; i++ {
			pc, err := s.read32(pcsrAddr)
			if err != nil {
				return err
			}
			c.PCs = append(c.PCs, pc)
		}
	}
	if c.Fault() != "" && !c.Lockup {
		pc, perr := s.read32(faultRecAddr)
		meta, merr := s.read32(faultRecAddr + 4)
		if perr == nil && merr == nil && meta>>24 == 0xFA && meta&0xFF == 0 {
			c.FaultKind, c.FaultPC = int(meta>>8&0xFF), pc
		}
	}
	return nil
}
