package stlinkusb

import "testing"

func TestBORLevel(t *testing.T) {
	cases := map[uint32]int{
		0x0BC6AAF0: 0, // BOR_LEV 00, RDP 0xAA (real board …0039 before, BOOT-SEQUENCE.md)
		0x0BC6AAFC: 3, // BOR_LEV 11 (after)
		0x0BC6AAF4: 1,
		0x0BC6AAF8: 2,
	}
	for v, want := range cases {
		if got := BORLevel(v); got != want {
			t.Fatalf("BORLevel(0x%08X)=%d want %d", v, got, want)
		}
	}
}

func TestComputeBORPrg(t *testing.T) {
	// The real board's OPTSR_CUR before: BOR 0, RDP 0xAA. Expect only bits 3:2 set.
	got, err := computeBORPrg(0x0BC6AAF0)
	if err != nil {
		t.Fatal(err)
	}
	if got != 0x0BC6AAFC {
		t.Fatalf("prg = 0x%08X, want 0x0BC6AAFC", got)
	}
	// Every other bit must be identical to the input.
	if (got &^ borLevMask) != (0x0BC6AAF0 &^ borLevMask) {
		t.Fatalf("prg changed bits outside BOR_LEV")
	}
	// A value already at BOR 3 still computes to the same (idempotent, no other change).
	if g2, _ := computeBORPrg(0x0BC6AAFC); g2 != 0x0BC6AAFC {
		t.Fatalf("idempotent prg = 0x%08X", g2)
	}
}

func TestComputeBORPrgRefusals(t *testing.T) {
	// RDP not 0xAA (here 0x55, half-protected-looking): refuse.
	if _, err := computeBORPrg(0x0BC655F0); err == nil {
		t.Fatal("RDP != 0xAA should be refused")
	}
	// Security bit set: refuse.
	if _, err := computeBORPrg(0x0BC6AAF0 | securityBit); err == nil {
		t.Fatal("security bit set should be refused")
	}
	// A prior change error flag set: refuse.
	if _, err := computeBORPrg(0x0BC6AAF0 | optChangeErrB); err == nil {
		t.Fatal("OPTCHANGEERR set should be refused")
	}
}

func TestCheckOnlyBOR(t *testing.T) {
	if err := checkOnlyBOR(0x0BC6AAF0, 0x0BC6AAFC); err != nil {
		t.Fatalf("only BOR changed should pass: %v", err)
	}
	if err := checkOnlyBOR(0x0BC6AAF0, 0x0BC7AAFC); err == nil {
		t.Fatal("a change outside BOR_LEV should fail")
	}
}

// borMem is the memTransport (proto_test.go) taught to model the option-byte
// change machine: writing OPTSR_PRG then OPTSTART applies PRG into OPTSR_CUR and
// clears OPT_BUSY, like the chip does. Knobs let a test force a busy-stuck chip
// or an OPTCHANGEERR so the refusal paths are exercised with no hardware.
type borMem struct {
	*memTransport
	busyStuck  bool // never clear OPT_BUSY after OPTSTART
	forceError bool // set OPTCHANGEERR in OPTSR_CUR after OPTSTART
	keysSeen   int  // OPTKEYR writes so far (two unlock the options)
}

func newBorMem(optsrCur uint32) *borMem {
	m := &borMem{memTransport: newMem()}
	m.mem[flashOPTSR_CUR] = optsrCur
	m.mem[flashOPTCR] = optLockBit // locked, as a chip powers up
	return m
}

func (f *borMem) WriteCmd(b []byte) error {
	// Let the base fake store the write first.
	if err := f.memTransport.WriteCmd(b); err != nil {
		return err
	}
	if len(f.writes) == 0 {
		return nil
	}
	// Two OPTKEYR writes clear OPTLOCK, like the chip's unlock sequence.
	if f.writes[len(f.writes)-1] == flashOPTKEYR {
		f.keysSeen++
		if f.keysSeen >= 2 {
			f.mem[flashOPTCR] &^= optLockBit
		}
	}
	// After a write to OPTCR that set OPTSTART, apply the pending OPTSR_PRG.
	if f.writes[len(f.writes)-1] == flashOPTCR {
		if f.mem[flashOPTCR]&optStartBit != 0 {
			prg := f.mem[flashOPTSR_PRG]
			if f.forceError {
				f.mem[flashOPTSR_CUR] = prg | optChangeErrB
			} else {
				f.mem[flashOPTSR_CUR] = prg
			}
			if f.busyStuck {
				f.mem[flashOPTSR_CUR] |= optBusyBit
			}
			f.mem[flashOPTCR] &^= optStartBit
		}
	}
	return nil
}

func TestEnsureBORNoChangeWhenAlready3(t *testing.T) {
	f := newBorMem(0x0BC6AAFC) // BOR already 3
	s := &session{t: f}
	r, err := s.ensureBOR()
	if err != nil {
		t.Fatal(err)
	}
	if r.Changed {
		t.Fatal("should not change an already-3 board")
	}
	if !r.OK || r.LevAfter != 3 {
		t.Fatalf("result = %+v", r)
	}
	// No write to the option registers at all.
	for _, a := range f.writes {
		if a == flashOPTSR_PRG || a == flashOPTCR || a == flashOPTKEYR {
			t.Fatalf("wrote option register 0x%08X when no change was needed", a)
		}
	}
}

func TestEnsureBORSetsFrom0To3(t *testing.T) {
	f := newBorMem(0x0BC6AAF0) // the real board's before value (BOR 0, RDP 0xAA)
	s := &session{t: f}
	r, err := s.ensureBOR()
	if err != nil {
		t.Fatal(err)
	}
	if !r.Changed || !r.OK {
		t.Fatalf("result = %+v", r)
	}
	if r.LevBefore != 0 || r.LevAfter != 3 {
		t.Fatalf("lev %d -> %d", r.LevBefore, r.LevAfter)
	}
	if r.Before != 0x0BC6AAF0 || r.After != 0x0BC6AAFC {
		t.Fatalf("OPTSR 0x%08X -> 0x%08X", r.Before, r.After)
	}
	// It unlocked (OPTKEYR written twice) and relocked (OPTLOCK set at the end).
	if f.mem[flashOPTCR]&optLockBit == 0 {
		t.Fatal("options left unlocked")
	}
	var keys int
	for _, a := range f.writes {
		if a == flashOPTKEYR {
			keys++
		}
	}
	if keys != 2 {
		t.Fatalf("OPTKEYR written %d times, want 2", keys)
	}
}

func TestEnsureBORRefusesBadRDP(t *testing.T) {
	f := newBorMem(0x0BC655F0) // RDP != 0xAA
	s := &session{t: f}
	if _, err := s.ensureBOR(); err == nil {
		t.Fatal("bad RDP should refuse")
	}
	for _, a := range f.writes {
		if a == flashOPTSR_PRG || a == flashOPTKEYR {
			t.Fatalf("wrote an option register 0x%08X despite refusal", a)
		}
	}
}

func TestEnsureBORBusyTimeout(t *testing.T) {
	f := newBorMem(0x0BC6AAF0)
	f.busyStuck = true
	s := &session{t: f}
	if _, err := s.ensureBOR(); err == nil {
		t.Fatal("a stuck OPT_BUSY should time out with an error")
	}
	// It must relock even after the timeout.
	if f.mem[flashOPTCR]&optLockBit == 0 {
		t.Fatal("options left unlocked after a busy timeout")
	}
}

func TestEnsureBOROptChangeErr(t *testing.T) {
	f := newBorMem(0x0BC6AAF0)
	f.forceError = true
	s := &session{t: f}
	if _, err := s.ensureBOR(); err == nil {
		t.Fatal("OPTCHANGEERR after the change should be an error")
	}
	// The error flag was cleared via OPTCCR, and the options relocked.
	cleared := false
	for _, a := range f.writes {
		if a == flashOPTCCR {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("OPTCHANGEERR not cleared via OPTCCR")
	}
	if f.mem[flashOPTCR]&optLockBit == 0 {
		t.Fatal("options left unlocked after OPTCHANGEERR")
	}
}
