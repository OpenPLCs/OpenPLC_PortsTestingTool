package stlinkusb

import (
	"fmt"
	"time"
)

// The ST-Link USB protocol: one command is a 16-byte buffer on the command OUT
// endpoint, followed by an optional fixed-length read on the data IN endpoint.
// These are the public protocol constants (the same OpenOCD's stlink_usb.c uses),
// restated here, not copied.
const cmdSize = 16

const (
	cmdGetVersion        = 0xF1
	cmdDebugCommand      = 0xF2
	cmdGetTargetVoltage  = 0xF7
	cmdApiV3GetVersionEx = 0xFB
)

// Subcommands under cmdDebugCommand (0xF2).
const (
	dbgApiV2Enter         = 0x30
	dbgEnterSWD           = 0xA3
	dbgExit               = 0x21
	dbgApiV2ReadIDCodes   = 0x31
	dbgReadMem32          = 0x07
	dbgWriteMem32         = 0x08
	dbgApiV2LastRWStatus2 = 0x3E
	dbgStatusOK           = 0x80 // STLINK_DEBUG_ERR_OK
)

// STM32H743 registers the LED3 blink touches (verified against OpenPLC_BootLoader
// Drivers/CMSIS stm32h743xx.h): RCC base 0x58024400 with AHB4ENR at +0xE0 and the
// GPIOE clock enable at bit 4; GPIOE base 0x58021000 with MODER/OTYPER/ODR/BSRR.
// LED3 (HBEAT, green) is PE2, high = on (HARDWARE-FACTS.md 「主控板（Bridge）上的三个 LED」).
const (
	rccAHB4ENR  = 0x580244E0
	rccGPIOEEN  = 1 << 4
	gpioeMODER  = 0x58021000 // +0x00
	gpioeOTYPER = 0x58021004 // +0x04
	gpioeODR    = 0x58021014 // +0x14
	gpioeBSRR   = 0x58021018 // +0x18
	// PE2 fields: MODER bits [5:4] (01 = general-purpose output), OTYPER bit 2
	// (0 = push-pull), BSRR BS2 = bit 2 (drive high), BR2 = bit 18 (drive low).
	pe2ModerMask = 0x3 << 4
	pe2ModerOut  = 0x1 << 4
	pe2OtyperBit = 1 << 2
	pe2SetHigh   = 1 << 2
	pe2SetLow    = 1 << 18
)

// session runs protocol commands over one open transport.
type session struct{ t transport }

// cmd sends one command (zero-padded to 16 bytes) and reads want bytes back;
// want==0 means the command returns no data.
func (s *session) cmd(out []byte, want int) ([]byte, error) {
	buf := make([]byte, cmdSize)
	copy(buf, out)
	if err := s.t.WriteCmd(buf); err != nil {
		return nil, err
	}
	if want == 0 {
		return nil, nil
	}
	in, err := s.t.Read(want)
	if err != nil {
		return nil, err
	}
	if len(in) < want {
		return nil, fmt.Errorf("ST-Link 回了 %d 字节，要 %d", len(in), want)
	}
	return in, nil
}

// version reads the firmware version. ST-Link v1/v2 encode it in six bytes;
// v3 needs the extended command. The returned string reads like ST's own, e.g.
// "V2J37S7" or "V3J13M4".
func (s *session) version() (string, error) {
	b, err := s.cmd([]byte{cmdGetVersion}, 6)
	if err != nil {
		return "", err
	}
	major, jtag, swim := parseVersion(b)
	if major < 3 {
		return fmt.Sprintf("V%dJ%dS%d", major, jtag, swim), nil
	}
	b, err = s.cmd([]byte{cmdApiV3GetVersionEx, 0x80}, 12)
	if err != nil {
		return "", err
	}
	v3major, v3jtag, msc := parseVersionV3(b)
	return fmt.Sprintf("V%dJ%dM%d", v3major, v3jtag, msc), nil
}

// voltage reads the target voltage in volts.
func (s *session) voltage() (float64, error) {
	b, err := s.cmd([]byte{cmdGetTargetVoltage}, 8)
	if err != nil {
		return 0, err
	}
	return parseVoltage(b)
}

// enterSWD connects the debug port in SWD mode without a reset and without
// halting the core (like STM32CubeProgrammer's mode=HOTPLUG).
func (s *session) enterSWD() error {
	b, err := s.cmd([]byte{cmdDebugCommand, dbgApiV2Enter, dbgEnterSWD}, 2)
	if err != nil {
		return err
	}
	if b[0] != dbgStatusOK {
		return fmt.Errorf("进入 SWD 调试失败（状态 0x%02X），多半是板子没上电或没接", b[0])
	}
	return nil
}

// exitDebug disconnects the debug port, leaving a running board running. Best
// effort: it is called on the way out and its error is not worth surfacing.
func (s *session) exitDebug() { _, _ = s.cmd([]byte{cmdDebugCommand, dbgExit}, 0) }

// idCode reads the debug port's IDCODE (for STM32H7 it is 0x6BA02477).
func (s *session) idCode() (uint32, error) {
	b, err := s.cmd([]byte{cmdDebugCommand, dbgApiV2ReadIDCodes}, 12)
	if err != nil {
		return 0, err
	}
	return le32(b[4:8]), nil
}

// readMem32 reads n bytes (a multiple of 4, aligned) over the debug port and
// checks the probe's last-read status. It writes nothing to the target.
func (s *session) readMem32(addr, n int) ([]byte, error) {
	out := []byte{cmdDebugCommand, dbgReadMem32,
		byte(addr), byte(addr >> 8), byte(addr >> 16), byte(addr >> 24),
		byte(n), byte(n >> 8)}
	data, err := s.cmd(out, n)
	if err != nil {
		return nil, err
	}
	st, err := s.cmd([]byte{cmdDebugCommand, dbgApiV2LastRWStatus2}, 12)
	if err != nil {
		return nil, err
	}
	if st[0] != dbgStatusOK {
		return nil, fmt.Errorf("读内存失败（状态 0x%02X）", st[0])
	}
	return data, nil
}

// writeMem32 writes len(data) bytes (a multiple of 4, aligned) over the debug
// port and checks the probe's last-write status. The 16-byte command carries the
// address and length; the data payload follows on the command OUT endpoint.
func (s *session) writeMem32(addr uint32, data []byte) error {
	n := len(data)
	hdr := []byte{cmdDebugCommand, dbgWriteMem32,
		byte(addr), byte(addr >> 8), byte(addr >> 16), byte(addr >> 24),
		byte(n), byte(n >> 8)}
	buf := make([]byte, cmdSize)
	copy(buf, hdr)
	if err := s.t.WriteCmd(buf); err != nil {
		return err
	}
	if err := s.t.WriteCmd(data); err != nil {
		return err
	}
	st, err := s.cmd([]byte{cmdDebugCommand, dbgApiV2LastRWStatus2}, 12)
	if err != nil {
		return err
	}
	if st[0] != dbgStatusOK {
		return fmt.Errorf("写内存失败（状态 0x%02X）", st[0])
	}
	return nil
}

// write32 writes one 32-bit word little-endian.
func (s *session) write32(addr, v uint32) error {
	return s.writeMem32(addr, []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)})
}

// read32 reads one 32-bit word little-endian.
func (s *session) read32(addr uint32) (uint32, error) {
	b, err := s.readMem32(int(addr), 4)
	if err != nil {
		return 0, err
	}
	return le32(b), nil
}

// RegSnap is one register saved before the blink and read back after the restore.
type RegSnap struct {
	Name     string `json:"name"`
	Addr     uint32 `json:"addr"`
	Saved    uint32 `json:"saved"`
	Restored uint32 `json:"restored"`
}

// BlinkLog is exactly what the LED3 blink saved, wrote and restored, so a run on
// the bench can be checked register by register (decision 218, the task's log).
type BlinkLog struct {
	SN         string    `json:"sn"`
	ClockWasOn bool      `json:"clock_was_on"`
	Toggles    int       `json:"toggles"`
	Regs       []RegSnap `json:"regs"`
	OK         bool      `json:"ok"` // every register read back equal to its saved value
}

// blinkLED drives LED3 (PE2, green HBEAT, high = on) on the Bridge board for the
// given number of seconds, overriding the firmware's own use of it for that time,
// then restores every register it touched exactly. It never resets or halts the
// core. The sequence: enter SWD (hotplug), save RCC_AHB4ENR + GPIOE MODER/OTYPER/
// ODR, enable the GPIOE clock (only if it was off), set PE2 push-pull output,
// toggle it via BSRR at ~4 Hz, then restore ODR, OTYPER, MODER and the clock bit
// (clock only when it was off before), reading each back to prove it is restored.
func blinkLED(t transport, seconds int) (BlinkLog, error) {
	var lg BlinkLog
	s := &session{t: t}
	if err := s.enterSWD(); err != nil {
		return lg, err
	}
	defer s.exitDebug()

	// Save the four registers.
	names := []struct {
		name string
		addr uint32
	}{
		{"RCC_AHB4ENR", rccAHB4ENR}, {"GPIOE_MODER", gpioeMODER},
		{"GPIOE_OTYPER", gpioeOTYPER}, {"GPIOE_ODR", gpioeODR},
	}
	saved := map[string]uint32{}
	for _, r := range names {
		v, err := s.read32(r.addr)
		if err != nil {
			return lg, fmt.Errorf("读 %s 失败：%w", r.name, err)
		}
		saved[r.name] = v
		lg.Regs = append(lg.Regs, RegSnap{Name: r.name, Addr: r.addr, Saved: v})
	}
	lg.ClockWasOn = saved["RCC_AHB4ENR"]&rccGPIOEEN != 0

	// Enable the GPIOE clock (only if it was off), then make PE2 a push-pull output.
	if !lg.ClockWasOn {
		if err := s.write32(rccAHB4ENR, saved["RCC_AHB4ENR"]|rccGPIOEEN); err != nil {
			return lg, err
		}
	}
	if err := s.write32(gpioeMODER, (saved["GPIOE_MODER"]&^pe2ModerMask)|pe2ModerOut); err != nil {
		return lg, err
	}
	if err := s.write32(gpioeOTYPER, saved["GPIOE_OTYPER"]&^pe2OtyperBit); err != nil {
		return lg, err
	}

	// Toggle PE2 via BSRR at ~4 Hz (on 125 ms, off 125 ms) for the whole time.
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	high := true
	for time.Now().Before(deadline) {
		bits := uint32(pe2SetLow)
		if high {
			bits = pe2SetHigh
		}
		if err := s.write32(gpioeBSRR, bits); err != nil {
			return lg, err
		}
		lg.Toggles++
		high = !high
		time.Sleep(125 * time.Millisecond)
	}

	// Restore exactly: ODR, then OTYPER, then MODER, then the clock bit (only when
	// it was off before). Read each back for the log.
	restore := []struct {
		name string
		addr uint32
		skip bool
	}{
		{"GPIOE_ODR", gpioeODR, false},
		{"GPIOE_OTYPER", gpioeOTYPER, false},
		{"GPIOE_MODER", gpioeMODER, false},
		{"RCC_AHB4ENR", rccAHB4ENR, lg.ClockWasOn}, // clock on before: left untouched
	}
	for _, r := range restore {
		if !r.skip {
			if err := s.write32(r.addr, saved[r.name]); err != nil {
				return lg, err
			}
		}
	}
	// Read every saved register back and compare.
	lg.OK = true
	for i := range lg.Regs {
		v, err := s.read32(lg.Regs[i].Addr)
		if err != nil {
			return lg, err
		}
		lg.Regs[i].Restored = v
		if v != lg.Regs[i].Saved {
			lg.OK = false
		}
	}
	if !lg.OK {
		return lg, fmt.Errorf("恢复后有寄存器和保存值不一致")
	}
	return lg, nil
}

// ---- pure parsing/formatting, unit-tested with a fake transport ----

// le32 reads a little-endian uint32 from the first four bytes.
func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

// parseVoltage turns the 8-byte voltage response into volts. The probe reports
// two ADC readings: adc[0] from the 1.2 V internal reference, adc[1] from
// VTARGET/2. So VTARGET = 2 * 1.2 * adc[1] / adc[0].
func parseVoltage(b []byte) (float64, error) {
	if len(b) < 8 {
		return 0, fmt.Errorf("电压回包只有 %d 字节", len(b))
	}
	ref := le32(b[0:4])
	tgt := le32(b[4:8])
	if ref == 0 {
		return 0, fmt.Errorf("电压回包的基准读数为 0")
	}
	return 2.0 * 1.2 * float64(tgt) / float64(ref), nil
}

// parseVersion decodes the six-byte v1/v2 version response. The first two bytes
// are a big-endian field: bits 15..12 the ST-Link major version, 11..6 the JTAG
// version, 5..0 the SWIM version.
func parseVersion(b []byte) (major, jtag, swim int) {
	if len(b) < 2 {
		return 0, 0, 0
	}
	v := int(b[0])<<8 | int(b[1])
	return (v >> 12) & 0x0F, (v >> 6) & 0x3F, v & 0x3F
}

// parseVersionV3 decodes the 12-byte extended (v3) version response: byte 0 the
// major version, byte 2 the JTAG version, byte 3 the mass-storage version.
func parseVersionV3(b []byte) (major, jtag, msc int) {
	if len(b) < 4 {
		return 0, 0, 0
	}
	return int(b[0]), int(b[2]), int(b[3])
}

// formatUID formats 12 bytes as three little-endian words, %08X each, exactly
// as the fixture firmware's pt.id prints the chip UID.
func formatUID(b []byte) string {
	s := ""
	for i := 0; i+4 <= len(b); i += 4 {
		s += fmt.Sprintf("%08X", le32(b[i:i+4]))
	}
	return s
}
