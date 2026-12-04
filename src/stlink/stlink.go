// Package stlink erases and writes a board's flash over ST-Link, through
// STM32_Programmer_CLI: the bootloader and the factory reset after step 6.
// Calibration values are written by the fixture firmware instead (pt.calw,
// decision 142). What each operation does and why:
// $PROD/docs/modules/M4/PORTTOOL-FLOW.md, C.3.5. Addresses: SECTOR-15.md.
package stlink

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const (
	FlashBase   = 0x08000000
	SectorSize  = 128 * 1024
	Sectors     = 16
	Sector15    = FlashBase + 15*SectorSize // 0x081E0000
	CalAreaSize = 8 * 1024
	// One flash word, the smallest unit H7 programs (SECTOR-15.md, layout).
	wordSize = 32
)

// CLI overrides the programmer's path. Tests set it; a bench never does.
var CLI string

// Run executes one programmer call and returns everything it printed. Tests
// replace it with stlinktest; nothing else does.
var Run = func(cli string, args ...string) (string, error) {
	out, err := exec.Command(cli, args...).CombinedOutput()
	return string(out), err
}

// TempDir is where the transfer files of one operation go. Tests set it.
var TempDir = os.TempDir

var errNotFound = errors.New("STM32_Programmer_CLI not found")

// ErrNotFound reports whether err means the programmer is not installed.
func ErrNotFound(err error) bool { return errors.Is(err, errNotFound) }

// Find locates STM32_Programmer_CLI the way the delivery's start.cmd does
// ($PORTTOOL/tools/delivery/start.cmd): the standalone install, PATH,
// then a search under the usual ST folders.
// RefuseReal makes Find (and so every ST-Link action: flashing, reading the
// chip, listing probes) refuse, so the PortTool test instance never drives an
// ST-Link (--test-instance, decision 214). It is the one choke point: ListProbes
// and OpenSN both call Find first. Tests set CLI, never this.
var RefuseReal bool

func Find() (string, error) {
	if RefuseReal {
		return "", errors.New("测试实例不驱动 ST-Link")
	}
	if CLI != "" {
		return CLI, nil
	}
	name := "STM32_Programmer_CLI"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var fixed, roots []string
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if d := os.Getenv(env); d != "" {
				fixed = append(fixed, filepath.Join(d, "STMicroelectronics", "STM32Cube", "STM32CubeProgrammer", "bin", name))
			}
		}
		fixed = append(fixed, filepath.Join(`C:\ST`, "STM32CubeProgrammer", "bin", name))
		if d := os.Getenv("ProgramFiles"); d != "" {
			roots = append(roots, filepath.Join(d, "ST"))
		}
		roots = append(roots, `C:\ST`, `D:\ST`)
	} else {
		// ST's Linux installer does not touch PATH. See PORTTOOL-FLOW.md C.3.5 in $PROD.
		sub := filepath.Join("STMicroelectronics", "STM32Cube", "STM32CubeProgrammer", "bin", name)
		if h, err := os.UserHomeDir(); err == nil {
			fixed = append(fixed, filepath.Join(h, sub))
		}
		fixed = append(fixed, filepath.Join("/usr/local", sub))
	}
	for _, p := range fixed {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, r := range roots {
		found := ""
		_ = filepath.WalkDir(r, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.EqualFold(d.Name(), name) {
				found = p
				return fs.SkipAll
			}
			return nil
		})
		if found != "" {
			return found, nil
		}
	}
	return "", errNotFound
}

// Programmer is one ST-Link attached to one board.
type Programmer struct {
	cli string
	sn  string // the probe's serial number; "" is whichever one is plugged in
}

// Open finds the programmer.
func Open() (Programmer, error) { return OpenSN("") }

// OpenSN is the probe with this serial number, for a PC carrying one probe per
// fixture station (decision 190); "" is the same as Open.
func OpenSN(sn string) (Programmer, error) {
	cli, err := Find()
	return Programmer{cli: cli, sn: sn}, err
}

// connect is the -c argument list, naming the probe when one was chosen.
func (p Programmer) connect() []string {
	if p.sn == "" {
		return []string{"-c", "port=SWD", "mode=UR"}
	}
	return []string{"-c", "port=SWD", "sn=" + p.sn, "mode=UR"}
}

func (p Programmer) call(args ...string) error {
	argv := append(p.connect(), args...)
	out, err := Run(p.cli, argv...)
	// The CLI can exit 0 after printing an error, so its words are checked too.
	if err != nil || strings.Contains(out, "Error") {
		return fmt.Errorf("STM32_Programmer_CLI %s: %v\n%s", strings.Join(args, " "), err, lastLines(out, 6))
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func hex32(v int) string { return "0x" + strings.ToUpper(strconv.FormatInt(int64(v), 16)) }

func (p Programmer) tempFile(name string) (string, func(), error) {
	dir, err := os.MkdirTemp(TempDir(), "porttool-stlink-")
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(dir, name), func() { os.RemoveAll(dir) }, nil
}

// Read uploads n bytes from addr.
func (p Programmer) Read(addr, n int) ([]byte, error) {
	path, done, err := p.tempFile("read.bin")
	if err != nil {
		return nil, err
	}
	defer done()
	if err := p.call("-u", hex32(addr), hex32(n), path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) != n {
		return nil, fmt.Errorf("read %d bytes at %s, wanted %d", len(data), hex32(addr), n)
	}
	return data, nil
}

// Erase erases whole sectors by number.
func (p Programmer) Erase(sectors ...int) error {
	args := []string{"-e"}
	for _, s := range sectors {
		args = append(args, strconv.Itoa(s))
	}
	return p.call(args...)
}

// writeUsed writes only the flash words of data that are not blank: blank
// words must stay erased so the bootloader can still append into them. All of
// them go in one sparse HEX file and one -w, because CubeProgrammer erases a
// sector before every -w into it (PORTTOOL-FLOW.md C.3.5).
func (p Programmer) writeUsed(addr int, data []byte) error {
	blank := bytes.Repeat([]byte{0xFF}, wordSize)
	var hex strings.Builder
	hi := -1
	for off := 0; off < len(data); off += wordSize {
		if bytes.Equal(data[off:off+wordSize], blank) {
			continue
		}
		for k := 0; k < wordSize; k += 16 {
			a := addr + off + k
			if a>>16 != hi {
				hi = a >> 16
				hexRecord(&hex, 4, 0, []byte{byte(hi >> 8), byte(hi)})
			}
			hexRecord(&hex, 0, a&0xFFFF, data[off+k:off+k+16])
		}
	}
	if hi < 0 {
		return nil // nothing to write
	}
	hex.WriteString(":00000001FF\n")
	path, done, err := p.tempFile("write.hex")
	if err != nil {
		return err
	}
	defer done()
	if err := os.WriteFile(path, []byte(hex.String()), 0o644); err != nil {
		return err
	}
	return p.call("-w", path, "-v")
}

// hexRecord appends one Intel HEX record.
func hexRecord(b *strings.Builder, typ, addr int, data []byte) {
	rec := append([]byte{byte(len(data)), byte(addr >> 8), byte(addr), byte(typ)}, data...)
	sum := byte(0)
	for _, x := range rec {
		sum += x
	}
	fmt.Fprintf(b, ":%X%02X\n", rec, -sum)
}

func (p Programmer) verify(addr int, want []byte) error {
	got, err := p.Read(addr, len(want))
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("read back at %s differs from what was written", hex32(addr))
	}
	return nil
}

// Backup-domain reset registers (stm32h743xx.h: PWR_BASE, RCC_BASE + BDCR).
const (
	PwrCR1  = 0x58024800
	PwrDBP  = 1 << 8
	RccBDCR = 0x58024470
	BDRST   = 1 << 16
)

// FlashBootloader erases sectors 0-14, writes the bootloader image (a .hex or
// .elf, which carry their own address), then resets the backup domain and the
// board. Sector 15 is left alone.
func (p Programmer) FlashBootloader(image string) error {
	sectors := make([]int, 0, 15)
	for s := 0; s <= 14; s++ {
		sectors = append(sectors, s)
	}
	if err := p.Erase(sectors...); err != nil {
		return err
	}
	if err := p.call("-w", image, "-v"); err != nil {
		return err
	}
	return p.resetBackupDomain()
}

// resetBackupDomain stops LSE so the bootloader restarts it at its own drive
// level; RTC time and backup registers are lost (decision 157, PORTTOOL-FLOW.md
// C.3.5). All writes go in one call: every mode=UR connect is a system reset,
// which clears DBP again.
func (p Programmer) resetBackupDomain() error {
	cr1, err := p.read32(PwrCR1)
	if err != nil {
		return err
	}
	return p.call("-w32", hex32(PwrCR1), hex32(cr1|PwrDBP),
		"-w32", hex32(RccBDCR), hex32(BDRST),
		"-w32", hex32(RccBDCR), "0x0",
		"-rst")
}

// read32 reads one word with -r32, whose size argument is in bytes and whose
// output lines read "0x<addr> : <word> ...".
func (p Programmer) read32(addr int) (int, error) {
	argv := append(p.connect(), "-r32", hex32(addr), "0x4")
	out, err := Run(p.cli, argv...)
	if err != nil || strings.Contains(out, "Error") {
		return 0, fmt.Errorf("STM32_Programmer_CLI -r32 %s: %v\n%s", hex32(addr), err, lastLines(out, 6))
	}
	m := regexp.MustCompile(`(?mi)^\s*` + hex32(addr) + `\s*:\s*([0-9a-f]{8})\b`).FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("STM32_Programmer_CLI -r32 %s: no value in its output\n%s", hex32(addr), lastLines(out, 6))
	}
	v, err := strconv.ParseUint(m[1], 16, 32)
	return int(v), err
}

// FactoryReset erases everything but the bootloader and the calibration
// values: the calibration area is read out, handed to keep (which must save it
// on the PC before anything is erased), sectors 1-15 are erased, and the area
// is written back (decision 94).
func (p Programmer) FactoryReset(keep func([]byte) error) error {
	cal, err := p.Read(Sector15, CalAreaSize)
	if err != nil {
		return err
	}
	if err := keep(cal); err != nil {
		return fmt.Errorf("calibration values not saved, nothing erased: %w", err)
	}
	sectors := make([]int, 0, 15)
	for s := 1; s <= 15; s++ {
		sectors = append(sectors, s)
	}
	if err := p.Erase(sectors...); err != nil {
		return err
	}
	if err := p.writeUsed(Sector15, cal); err != nil {
		return err
	}
	if err := p.verify(Sector15, cal); err != nil {
		return err
	}
	return p.call("-rst")
}

// FlashFixture writes the fixture image the way `start.sh flash` does: -d
// erases only the sectors the image covers, so sector 15 keeps its
// calibration values (PORTTOOL-FLOW.md C.3.5, C.3.10).
func (p Programmer) FlashFixture(image string) error {
	return p.call("-d", image, "-v", "-rst")
}

// Blank says whether the chip behind this probe has nothing in sector 0. It
// connects with mode=HOTPLUG, which reads without resetting a running board.
func (p Programmer) Blank() (bool, error) {
	path, done, err := p.tempFile("head.bin")
	if err != nil {
		return false, err
	}
	defer done()
	argv := []string{"-c", "port=SWD", "mode=HOTPLUG"}
	if p.sn != "" {
		argv = append(argv, "sn="+p.sn)
	}
	out, err := Run(p.cli, append(argv, "-u", hex32(FlashBase), "0x4", path)...)
	if err != nil || strings.Contains(out, "Error") {
		return false, fmt.Errorf("STM32_Programmer_CLI read at %s: %v\n%s", hex32(FlashBase), err, lastLines(out, 6))
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) != 4 {
		return false, fmt.Errorf("read %d bytes at %s, wanted 4", len(b), hex32(FlashBase))
	}
	return bytes.Equal(b, []byte{0xFF, 0xFF, 0xFF, 0xFF}), nil
}
