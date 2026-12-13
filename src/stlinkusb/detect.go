package stlinkusb

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strconv"
)

// Detection: does the chip behind a chosen ST-Link carry the fixture firmware
// this PortTool ships? This reads the chip's flash over SWD (read-only, chunked,
// no reset/halt) and compares it with the shipped image, and ClassifyFixture is
// the pure decision so it can be unit-tested on fake flash contents. The
// authoritative "usable" test is still whether the control port answers pt.id
// with this UID (ptpanel); this only says what is written in flash.
// Decision 218, PORTTOOL-FLOW.md C.3.5.

// FlashBase is where the STM32H743's main flash (and the fixture image) starts.
const FlashBase = 0x08000000

// FlashSize is the chip's main flash size (2 MB); detection never reads past it.
const FlashSize = 0x200000

// readChunk is how many bytes one readMem32 call takes during detection. The
// ST-Link bulk read handles a few KB per command; 1 KB keeps well inside every
// firmware's limit and still reads a whole fixture image in a few dozen calls.
const readChunk = 1024

// FixtureSig is an ASCII marker the fixture firmware provably carries: pt.id
// prints "uid=... porttool=<version>", so the literal "porttool" is in the image
// of every fixture build. A chip that differs from the shipped image but still
// carries this marker is some other fixture build, not foreign firmware.
var FixtureSig = []byte("porttool")

// FixtureClass is what detection found written in the chip's flash.
type FixtureClass string

const (
	// ClassUnpowered: the board is not powered, so nothing could be read.
	ClassUnpowered FixtureClass = "unpowered"
	// ClassBlank: the flash over the image's range is erased (all 0xFF).
	ClassBlank FixtureClass = "blank"
	// ClassShipped: the flash matches the fixture image this PortTool ships.
	ClassShipped FixtureClass = "shipped"
	// ClassOtherVersion: a fixture build, but not the shipped one (carries the
	// fixture marker yet differs from the shipped image).
	ClassOtherVersion FixtureClass = "other_version"
	// ClassOtherFirmware: not blank, not a fixture (no fixture marker).
	ClassOtherFirmware FixtureClass = "other_firmware"
)

// Usable reports whether a class means the board can be used as-is (the fixture
// is present); the control-port pt.id answer is the final gate in ptpanel.
func (c FixtureClass) Usable() bool { return c == ClassShipped }

// ClassifyFixture decides what the chip carries from the bytes read off its flash
// (chip) and the fixture image this PortTool ships (shipped), read over the same
// address range and the same length. sig is an ASCII marker the fixture image
// provably contains (FixtureSig). It is pure so it can be tested on fake flash.
func ClassifyFixture(powered bool, chip, shipped, sig []byte) FixtureClass {
	if !powered {
		return ClassUnpowered
	}
	if allErased(chip) {
		return ClassBlank
	}
	if len(shipped) > 0 && len(chip) == len(shipped) && bytes.Equal(chip, shipped) {
		return ClassShipped
	}
	if len(sig) > 0 && bytes.Contains(chip, sig) {
		return ClassOtherVersion
	}
	return ClassOtherFirmware
}

// allErased reports whether a non-empty slice is all 0xFF (erased flash).
func allErased(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	for _, x := range b {
		if x != 0xFF {
			return false
		}
	}
	return true
}

// PrimarySegment parses an Intel HEX image (the shipped fixture .hex) and returns
// the bytes of the flash region that starts at base, with any internal gaps
// filled with 0xFF (as erased flash reads back), up to maxLen bytes. Records
// outside [base, base+maxLen) (option bytes and the like) are ignored, so the
// result is exactly the main flash image to compare the chip against.
func PrimarySegment(hexData []byte, base uint32, maxLen int) ([]byte, error) {
	cells := map[uint32]byte{}
	var hi uint32 // one past the highest address placed
	var upper uint32
	seen := false
	for _, line := range splitHexLines(hexData) {
		if len(line) == 0 {
			continue
		}
		rec, err := parseHexRecord(line)
		if err != nil {
			return nil, err
		}
		switch rec.typ {
		case 0x00: // data
			addr := upper | uint32(rec.addr)
			for i, b := range rec.data {
				a := addr + uint32(i)
				if a < base || a >= base+uint32(maxLen) {
					continue
				}
				cells[a] = b
				if a+1 > hi {
					hi = a + 1
				}
				seen = true
			}
		case 0x01: // EOF
		case 0x02: // extended segment address
			upper = uint32(rec.data[0])<<12 | uint32(rec.data[1])<<4
		case 0x04: // extended linear address
			upper = (uint32(rec.data[0])<<8 | uint32(rec.data[1])) << 16
		}
	}
	if !seen {
		return nil, fmt.Errorf("no image bytes at 0x%08X in the shipped fixture .hex", base)
	}
	out := make([]byte, hi-base)
	for i := range out {
		out[i] = 0xFF
	}
	for a, b := range cells {
		out[a-base] = b
	}
	return out, nil
}

type hexRecord struct {
	addr uint16
	typ  byte
	data []byte
}

// parseHexRecord parses one ":llaaaatt[dd...]cc" Intel HEX line.
func parseHexRecord(line []byte) (hexRecord, error) {
	if line[0] != ':' {
		return hexRecord{}, fmt.Errorf("Intel HEX line without ':'")
	}
	raw, err := hex.DecodeString(string(line[1:]))
	if err != nil {
		return hexRecord{}, err
	}
	if len(raw) < 5 {
		return hexRecord{}, fmt.Errorf("Intel HEX line too short")
	}
	n := int(raw[0])
	if len(raw) != 5+n {
		return hexRecord{}, fmt.Errorf("Intel HEX length byte %d does not match line", n)
	}
	var sum byte
	for _, b := range raw {
		sum += b
	}
	if sum != 0 {
		return hexRecord{}, fmt.Errorf("Intel HEX checksum mismatch")
	}
	return hexRecord{
		addr: uint16(raw[1])<<8 | uint16(raw[2]),
		typ:  raw[3],
		data: raw[4 : 4+n],
	}, nil
}

// splitHexLines splits on CR/LF without allocating a scanner.
func splitHexLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i <= len(b); i++ {
		if i == len(b) || b[i] == '\n' || b[i] == '\r' {
			if i > start {
				out = append(out, bytes.TrimSpace(b[start:i]))
			}
			start = i + 1
		}
	}
	return out
}

// DetectResult is what detection read off the chip behind one ST-Link.
type DetectResult struct {
	SN        string       `json:"sn"`
	Powered   bool         `json:"powered"`
	Volts     float64      `json:"volts"`
	UID       string       `json:"uid,omitempty"`
	IDCode    uint32       `json:"idcode,omitempty"`
	Class     FixtureClass `json:"class"`
	ReadBytes int          `json:"read_bytes,omitempty"`
	Err       string       `json:"err,omitempty"`
}

// Detect reads the chip behind the ST-Link with serial sn and classifies its
// flash against the shipped fixture image (shipped), read over [FlashBase,
// FlashBase+len(shipped)). It is strictly read-only: voltage, then (when powered)
// SWD hotplug, UID, chunked flash reads, clean exit. It never writes, resets or
// halts. The test instance refuses it (RefuseReal), like every other real-probe
// call.
func Detect(sn string, shipped []byte) (DetectResult, error) {
	busMu.Lock()
	defer busMu.Unlock()
	if RefuseReal {
		return DetectResult{}, errRefused
	}
	ops, err := openers()
	if err != nil {
		return DetectResult{}, err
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
		res := detectOn(t, shipped)
		res.SN = sn
		_ = t.Close()
		return res, nil
	}
	return DetectResult{}, fmt.Errorf("没找到序列号 %s 的 ST-Link", sn)
}

// detectOn runs the read sequence over one open transport.
func detectOn(t transport, shipped []byte) DetectResult {
	s := &session{t: t}
	var r DetectResult
	v, err := s.voltage()
	if err != nil {
		r.Err = err.Error()
		return r
	}
	r.Volts = v
	r.Powered = v > PoweredVolts
	if !r.Powered {
		r.Class = ClassUnpowered
		return r
	}
	if err := s.enterSWD(); err != nil {
		r.Err = err.Error()
		return r
	}
	defer s.exitDebug()
	if r.IDCode, err = s.idCode(); err != nil {
		r.Err = err.Error()
		return r
	}
	if uid, err := s.readMem32(UIDBase, 12); err == nil {
		r.UID = formatUID(uid)
	}
	chip, err := s.readFlash(FlashBase, len(shipped))
	if err != nil {
		r.Err = err.Error()
		return r
	}
	r.ReadBytes = len(chip)
	r.Class = ClassifyFixture(true, chip, shipped, FixtureSig)
	return r
}

// readFlash reads n bytes starting at addr in readChunk-sized, word-aligned
// pieces over the debug port. It writes nothing to the target.
func (s *session) readFlash(addr uint32, n int) ([]byte, error) {
	out := make([]byte, 0, n)
	for off := 0; off < n; off += readChunk {
		want := readChunk
		if n-off < want {
			want = n - off
		}
		if want%4 != 0 {
			want += 4 - want%4 // readMem32 wants a multiple of 4
		}
		b, err := s.readMem32(int(addr)+off, want)
		if err != nil {
			return nil, err
		}
		if off+len(b) > n {
			b = b[:n-off]
		}
		out = append(out, b...)
	}
	return out, nil
}

// VersionLess reports whether dotted version a is older than b (shared shape with
// line.go's verNewer; kept here so detection can order fixture versions too).
func VersionLess(a, b string) bool {
	as, bs := splitVer(a), splitVer(b)
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func splitVer(v string) []int {
	var out []int
	for _, p := range bytes.Split([]byte(v), []byte(".")) {
		n, _ := strconv.Atoi(string(p))
		out = append(out, n)
	}
	return out
}
