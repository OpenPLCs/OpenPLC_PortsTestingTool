package stlinkusb

import (
	"fmt"
	"testing"
)

// fakeTransport scripts the bytes a probe would return. Each command's expected
// reply is pushed in order; WriteCmd records the command byte for sanity.
type fakeTransport struct {
	replies [][]byte
	cmds    [][]byte
	serial  string
}

func (f *fakeTransport) Serial() (string, error) { return f.serial, nil }
func (f *fakeTransport) WriteCmd(b []byte) error {
	f.cmds = append(f.cmds, append([]byte(nil), b...))
	return nil
}
func (f *fakeTransport) Read(n int) ([]byte, error) {
	if len(f.replies) == 0 {
		return nil, fmt.Errorf("no scripted reply")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	if len(r) < n {
		return r, nil
	}
	return r[:n], nil
}
func (f *fakeTransport) Close() error { return nil }

func TestParseVoltage(t *testing.T) {
	// ref ADC = 1489, target ADC = 2048 -> 2*1.2*2048/1489 = 3.301 V.
	b := append(le(1489), le(2048)...)
	v, err := parseVoltage(b)
	if err != nil {
		t.Fatal(err)
	}
	if v < 3.29 || v > 3.31 {
		t.Fatalf("voltage = %v, want ~3.30", v)
	}
	// An unpowered target reads near zero.
	b = append(le(1489), le(40)...)
	v, _ = parseVoltage(b)
	if v > PoweredVolts {
		t.Fatalf("unpowered voltage = %v, should be <= %v", v, PoweredVolts)
	}
	if _, err := parseVoltage(append(le(0), le(2048)...)); err == nil {
		t.Fatal("ref=0 should error")
	}
	if _, err := parseVoltage([]byte{1, 2, 3}); err == nil {
		t.Fatal("short buffer should error")
	}
}

func TestParseVersion(t *testing.T) {
	// 0x2498 -> stlink 2, jtag 18, swim 24.
	major, jtag, swim := parseVersion([]byte{0x24, 0x98})
	if major != 2 || jtag != 18 || swim != 24 {
		t.Fatalf("got V%dJ%dS%d, want V2J18S24", major, jtag, swim)
	}
}

func TestParseVersionV3(t *testing.T) {
	// major 3, jtag at byte 2 = 13, msc at byte 3 = 4.
	major, jtag, msc := parseVersionV3([]byte{3, 0, 13, 4, 1, 0, 0, 0, 0x83, 0x04, 0x54, 0x37})
	if major != 3 || jtag != 13 || msc != 4 {
		t.Fatalf("got V%dJ%dM%d, want V3J13M4", major, jtag, msc)
	}
}

func TestFormatUID(t *testing.T) {
	// 003900293432510339393938: three little-endian words, %08X each.
	b := []byte{0x29, 0x00, 0x39, 0x00, 0x03, 0x51, 0x32, 0x34, 0x38, 0x39, 0x39, 0x39}
	got := formatUID(b)
	want := "003900293432510339393938"
	if got != want {
		t.Fatalf("formatUID = %s, want %s", got, want)
	}
}

func TestSessionVersionV3(t *testing.T) {
	f := &fakeTransport{replies: [][]byte{
		{0x30, 0x00, 0, 0, 0, 0},                                 // GET_VERSION -> stlink major 3
		{3, 0, 13, 4, 1, 0, 0, 0, 0x83, 0x04, 0x54, 0x37},        // APIV3 -> V3J13M4
	}}
	s := &session{t: f}
	fw, err := s.version()
	if err != nil {
		t.Fatal(err)
	}
	if fw != "V3J13M4" {
		t.Fatalf("fw = %s, want V3J13M4", fw)
	}
}

func TestSessionReadMem32(t *testing.T) {
	uid := []byte{0x29, 0x00, 0x39, 0x00, 0x03, 0x51, 0x32, 0x34, 0x38, 0x39, 0x39, 0x39}
	f := &fakeTransport{replies: [][]byte{
		uid, // READMEM_32BIT data
		{dbgStatusOK, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, // LAST_RW_STATUS2 OK
	}}
	s := &session{t: f}
	got, err := s.readMem32(UIDBase, 12)
	if err != nil {
		t.Fatal(err)
	}
	if formatUID(got) != "003900293432510339393938" {
		t.Fatalf("uid = %s", formatUID(got))
	}
	// The command carries the address little-endian at bytes 2..5.
	cmd := f.cmds[0]
	if cmd[0] != cmdDebugCommand || cmd[1] != dbgReadMem32 {
		t.Fatalf("command head = %02X %02X", cmd[0], cmd[1])
	}
	gotAddr := le32(cmd[2:6])
	if gotAddr != UIDBase {
		t.Fatalf("addr = %08X, want %08X", gotAddr, UIDBase)
	}
}

func TestSessionReadMem32Fault(t *testing.T) {
	f := &fakeTransport{replies: [][]byte{
		make([]byte, 12),
		{0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, // status not OK
	}}
	s := &session{t: f}
	if _, err := s.readMem32(UIDBase, 12); err == nil {
		t.Fatal("non-OK status should error")
	}
}

func le(v uint32) []byte {
	return []byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}
}

// memTransport is a stateful fake register file: readMem32 returns what is in
// mem, writeMem32 stores into it, and the debug subcommands answer OK. It lets
// the LED-blink save/restore be checked register by register without hardware.
type memTransport struct {
	mem      map[uint32]uint32
	pending  []byte // bytes the next Read returns
	waitAddr uint32 // writeMem32: address the data payload goes to
	waiting  bool
	writes   []uint32 // addresses written, in order (for assertions)
}

func newMem() *memTransport { return &memTransport{mem: map[uint32]uint32{}} }

func (f *memTransport) Serial() (string, error) { return "FAKESN", nil }
func (f *memTransport) Close() error            { return nil }

func (f *memTransport) WriteCmd(b []byte) error {
	if f.waiting {
		// This is a writeMem32 data payload.
		f.mem[f.waitAddr] = le32(b)
		f.writes = append(f.writes, f.waitAddr)
		f.waiting = false
		return nil
	}
	if len(b) < 2 || b[0] != cmdDebugCommand {
		return nil
	}
	switch b[1] {
	case dbgApiV2Enter:
		f.pending = []byte{dbgStatusOK, 0}
	case dbgReadMem32:
		addr := le32(b[2:6])
		f.pending = le(f.mem[addr])
	case dbgWriteMem32:
		f.waitAddr = le32(b[2:6])
		f.waiting = true
	case dbgApiV2LastRWStatus2:
		f.pending = make([]byte, 12)
		f.pending[0] = dbgStatusOK
	}
	return nil
}

func (f *memTransport) Read(n int) ([]byte, error) {
	r := f.pending
	if len(r) < n {
		r = append(r, make([]byte, n-len(r))...)
	}
	return r[:n], nil
}

func TestBlinkLEDSaveRestore(t *testing.T) {
	f := newMem()
	// A firmware that already drives PE2: clock on, PE2 an output, some ODR bits set.
	f.mem[rccAHB4ENR] = 0x000000FF | rccGPIOEEN
	f.mem[gpioeMODER] = 0x12345678
	f.mem[gpioeOTYPER] = 0x0000ABCD
	f.mem[gpioeODR] = 0x00000004 // PE2 high
	saved := map[uint32]uint32{rccAHB4ENR: f.mem[rccAHB4ENR], gpioeMODER: f.mem[gpioeMODER],
		gpioeOTYPER: f.mem[gpioeOTYPER], gpioeODR: f.mem[gpioeODR]}

	lg, err := blinkLED(f, 0) // 0 s: no toggles, just save + set + restore
	if err != nil {
		t.Fatal(err)
	}
	if !lg.OK {
		t.Fatal("blink log not OK")
	}
	if !lg.ClockWasOn {
		t.Fatal("clock should be reported as on")
	}
	// Every touched register must be back exactly where it started.
	for addr, want := range saved {
		if f.mem[addr] != want {
			t.Fatalf("reg %08X = %08X, want %08X (not restored)", addr, f.mem[addr], want)
		}
	}
	// The log records every save == restore.
	for _, r := range lg.Regs {
		if r.Saved != r.Restored {
			t.Fatalf("%s saved %08X restored %08X", r.Name, r.Saved, r.Restored)
		}
	}
}

func TestBlinkLEDClockOffRestored(t *testing.T) {
	f := newMem()
	// A blank chip: clock off (GPIOEEN clear), registers at reset.
	f.mem[rccAHB4ENR] = 0x00000000
	f.mem[gpioeMODER] = 0xFFFFFFFF // H7 GPIOE reset value
	f.mem[gpioeOTYPER] = 0
	f.mem[gpioeODR] = 0
	lg, err := blinkLED(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	if lg.ClockWasOn {
		t.Fatal("clock should be reported off")
	}
	// The clock bit we enabled must be cleared again.
	if f.mem[rccAHB4ENR]&rccGPIOEEN != 0 {
		t.Fatal("GPIOE clock left enabled on a chip where it was off")
	}
	if f.mem[gpioeMODER] != 0xFFFFFFFF {
		t.Fatalf("MODER = %08X, want FFFFFFFF", f.mem[gpioeMODER])
	}
}

func TestBlinkLEDToggles(t *testing.T) {
	f := newMem()
	f.mem[rccAHB4ENR] = rccGPIOEEN
	lg, err := blinkLED(f, 1) // one second at ~4 Hz
	if err != nil {
		t.Fatal(err)
	}
	if lg.Toggles < 4 {
		t.Fatalf("toggles = %d, want several in one second", lg.Toggles)
	}
}

func TestCoreOnRunning(t *testing.T) {
	f := newMem()
	f.mem[dhcsrAddr] = sRetireST | sSleep
	f.mem[icsrAddr] = 0
	f.mem[demcrAddr] = 0x00000400 // VC_HARDERR only, TRCENA off
	f.mem[pcsrAddr] = 0x08041234
	var c CoreState
	if err := coreOn(&session{t: f}, &c); err != nil {
		t.Fatal(err)
	}
	if c.Halted || c.Lockup || c.Fault() != "" || !c.Retiring || c.PC() != 0x08041234 || len(c.PCs) != pcSamples {
		t.Fatalf("running core read as %+v", c)
	}
	if f.mem[demcrAddr] != 0x00000400 {
		t.Fatalf("DEMCR left at %08X, want it put back", f.mem[demcrAddr])
	}
}

func TestCoreOnHardFault(t *testing.T) {
	f := newMem()
	f.mem[dhcsrAddr] = sRetireST
	f.mem[icsrAddr] = 3
	f.mem[cfsrAddr] = 0x00008200
	f.mem[hfsrAddr] = 0x40000000
	f.mem[demcrAddr] = trcena
	f.mem[pcsrAddr] = 0x08000ABC
	f.mem[faultRecAddr] = 0x0804DEAD
	f.mem[faultRecAddr+4] = 0xFA000100 | 0x00330000
	var c CoreState
	if err := coreOn(&session{t: f}, &c); err != nil {
		t.Fatal(err)
	}
	if c.Fault() != "HardFault" || c.PC() != 0x0804DEAD || c.FaultKind != 1 || c.HFSR != 0x40000000 {
		t.Fatalf("faulted core read as %+v", c)
	}
	for _, a := range f.writes {
		if a == demcrAddr {
			t.Fatal("DEMCR written although TRCENA was already on")
		}
	}
}
