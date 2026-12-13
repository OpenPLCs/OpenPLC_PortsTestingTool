// Package stlinkusb talks to an ST-Link debug probe directly over USB, with our
// own code and no STM32_Programmer_CLI and no libusb: it lists the probes, reads
// each one's target voltage (is the board powered?) and, when powered, reads the
// chip's unique ID without resetting or halting a running board, and it can blink
// a chosen probe's COM LED so a person can tell two identical probes apart.
//
// The USB protocol facts (command bytes, the voltage formula, the SWD/debug
// subcommands) are the public ST-Link protocol, the same one OpenOCD's
// stlink_usb.c speaks; this file is written from those facts, not copied (OpenOCD
// is GPL, this repository is BSD, see LICENSE).
//
// What still goes through STM32_Programmer_CLI and why: flashing the bootloader,
// the factory reset, option bytes (src/stlink). Those write flash and must match
// ST's own tool exactly; this package is strictly read-only towards the board
// (only the debug-port reads needed for the UID, no reset, no halt, no writes).
//
// Platforms: Windows uses WinUSB through syscalls (usb_windows.go), Linux uses
// usbfs ioctls (usb_linux.go), macOS is unsupported and the caller falls back to
// STM32_Programmer_CLI (usb_darwin.go). No cgo on any of them.
//
// See $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.5, decision 218.
package stlinkusb

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// RefuseReal makes List and Blink refuse to touch any probe, so the PortTool test
// instance never drives real hardware (--test-instance, decision 214). It is the
// mirror of stlink.RefuseReal for the CLI path.
var RefuseReal bool

// busMu serialises every probe operation in this process (List, Blink, Detect,
// ReadBOR, EnsureBOR): WinUSB opens a probe exclusively, so a listing that ran
// while a blink or a detection held the probe got "Access is denied" and the
// panel showed the registered probe as 没插.
var busMu sync.Mutex

// Lock and Unlock hold every probe in this process for an outside user: the
// panel wraps each STM32_Programmer_CLI call (flashing) in them, so no listing,
// detection or blink opens a probe while ST's tool works on it.
func Lock()   { busMu.Lock() }
func Unlock() { busMu.Unlock() }

// LockWithin takes the probes when they come free within d (a flash in
// progress holds them), false when not. A quitting panel uses it so it never
// leaves a probe mid-command (decision 232); the lock is then kept.
func LockWithin(d time.Duration) bool {
	end := time.Now().Add(d)
	for {
		if busMu.TryLock() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ErrUnsupported is returned by List and Blink on an OS without a USB backend
// (macOS); the caller then falls back to STM32_Programmer_CLI.
var ErrUnsupported = errors.New("stlinkusb: 这个系统没有自带的 ST-Link USB 支持")

var errRefused = errors.New("测试实例不驱动 ST-Link")

// UIDBase is where the STM32H7 keeps its 96-bit unique ID (same as stlink.UIDBase).
const UIDBase = 0x1FF1E800

// PoweredVolts is the target voltage above which the board counts as powered.
// An unpowered target reads near 0 V (0.08 V was seen on the bench); a 3.3 V
// board reads ~3.3 V. 1.5 V sits well clear of both.
const PoweredVolts = 1.5

// dhcsr and sHalt read the core's debug status to prove a running board was left
// running: S_HALT is 0 while the core runs (ARMv7-M DHCSR, 0xE000EDF0).
const (
	dhcsrAddr = 0xE000EDF0
	sHalt     = 1 << 17
)

// Probe is one ST-Link as this package sees it.
type Probe struct {
	SN      string  `json:"sn"`
	FW      string  `json:"fw"`
	Volts   float64 `json:"volts"`
	Powered bool    `json:"powered"`
	// Target is the chip's UID formatted like pt.id (three words, %08X each),
	// empty with Err set when none answered (no board, unpowered, probe busy).
	Target string `json:"target,omitempty"`
	IDCode uint32 `json:"idcode,omitempty"`
	Err    string `json:"err,omitempty"`
	// Halted: the core was found stopped (S_HALT=1) - e.g. a blank chip after
	// reset. A fact about the board, not a failed read: the UID is still valid.
	Halted bool `json:"halted,omitempty"`
	// NoAnswer: the probe itself did not answer (version or voltage), even after
	// a reset of its pipes - stuck, not "the board has no power" (decision 232).
	NoAnswer bool `json:"noanswer,omitempty"`
}

// resetter is a transport that can clear a stuck probe (WinUSB).
type resetter interface{ Reset() }

// transport is one open ST-Link's bulk command/data channel. The platform files
// provide it; proto_test.go provides a fake one.
type transport interface {
	// Serial reads the probe's USB serial number (its iSerialNumber string).
	Serial() (string, error)
	// WriteCmd sends one command buffer on the command OUT endpoint.
	WriteCmd(b []byte) error
	// Read reads n bytes from the data IN endpoint.
	Read(n int) ([]byte, error)
	Close() error
}

// Supported reports whether this OS has a USB backend (false on macOS).
func Supported() bool { return supported }

// List enumerates every ST-Link and, for each, reads its firmware version and
// target voltage, and when powered reads the chip UID and DP IDCODE. It opens
// each probe only as long as needed and closes it, so STM32_Programmer_CLI can
// still open it for flashing.
func List() ([]Probe, error) {
	busMu.Lock()
	defer busMu.Unlock()
	if RefuseReal {
		return nil, errRefused
	}
	ops, err := openers()
	if err != nil {
		return nil, err
	}
	out := make([]Probe, 0, len(ops))
	for _, open := range ops {
		out = append(out, readProbe(open))
	}
	return out, nil
}

// Blink flashes the board's LED3 (PE2, green HBEAT, high = on) behind the chosen
// probe for seconds seconds (clamped to 5..10) so a person can tell two identical
// probes apart by which board's green light blinks. It drives the LED over SWD
// (hotplug, no reset, no halt) and restores every register it touched exactly
// (decision 218, the old COM-LED method did not blink). The returned BlinkLog
// records what was saved, written and restored.
func Blink(sn string, seconds int) (BlinkLog, error) {
	busMu.Lock()
	defer busMu.Unlock()
	if RefuseReal {
		return BlinkLog{}, errRefused
	}
	if seconds < 5 {
		seconds = 5
	}
	if seconds > 10 {
		seconds = 10
	}
	ops, err := openers()
	if err != nil {
		return BlinkLog{}, err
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
		lg, berr := blinkLED(t, seconds)
		lg.SN = sn
		_ = t.Close()
		return lg, berr
	}
	return BlinkLog{}, fmt.Errorf("没找到序列号 %s 的 ST-Link", sn)
}

// readProbe opens one probe, reads everything, and closes it. Any step that
// fails leaves Err set but still returns what was read.
func readProbe(open func() (transport, error)) Probe {
	t, err := open()
	if err != nil {
		return Probe{Err: err.Error()}
	}
	defer t.Close()
	s := &session{t: t}
	var p Probe
	if p.SN, err = t.Serial(); err != nil {
		p.Err = err.Error()
		return p
	}
	// A probe left mid-command answers its next command wrongly or not at all:
	// reset once and ask again before calling it stuck (decision 232).
	if p.FW, err = s.version(); err != nil {
		if r, ok := t.(resetter); ok {
			r.Reset()
			p.FW, err = s.version()
		}
		if err != nil {
			p.Err, p.NoAnswer = err.Error(), true
			return p
		}
	}
	if p.Volts, err = s.voltage(); err != nil {
		if r, ok := t.(resetter); ok {
			r.Reset()
			p.Volts, err = s.voltage()
		}
		if err != nil {
			p.Err, p.NoAnswer = err.Error(), true
			return p
		}
	}
	p.Powered = p.Volts > PoweredVolts
	if !p.Powered {
		return p
	}
	// Powered: enter SWD without reset/halt, read IDCODE and the UID, confirm
	// the core was not halted, then leave debug cleanly so the board runs on.
	if err := s.enterSWD(); err != nil {
		p.Err = err.Error()
		return p
	}
	defer s.exitDebug()
	if p.IDCode, err = s.idCode(); err != nil {
		p.Err = err.Error()
		return p
	}
	uid, err := s.readMem32(UIDBase, 12)
	if err != nil {
		p.Err = err.Error()
		return p
	}
	p.Target = formatUID(uid)
	// Proof the running board is still running: S_HALT must be 0.
	if st, err := s.readMem32(dhcsrAddr, 4); err == nil {
		if le32(st)&sHalt != 0 {
			p.Halted = true
		}
	}
	return p
}
