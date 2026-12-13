package stlink_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"PortTool/src/stlink"
	"PortTool/src/stlink/stlinktest"
)

func fake(t *testing.T) *stlinktest.Flash {
	t.Helper()
	f, restore := stlinktest.Install(t.TempDir())
	t.Cleanup(restore)
	return f
}

func open(t *testing.T) stlink.Programmer {
	t.Helper()
	p, err := stlink.Open()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Root area, metadata and the marker are what sector 15 holds besides the
// calibration area.
func seedSector15(f *stlinktest.Flash) (root, meta, marker []byte) {
	root = bytes.Repeat([]byte{0x4F}, 160)
	meta = bytes.Repeat([]byte{0x4D}, 224)
	marker = bytes.Repeat([]byte{0x53}, 32)
	f.Put(stlink.Sector15+0x2000, root)
	f.Put(stlink.Sector15+0x4000, meta)
	f.Put(0x081FFFE0, marker)
	return
}

func image(fill byte) []byte {
	img := bytes.Repeat([]byte{0xFF}, stlink.CalAreaSize)
	copy(img, bytes.Repeat([]byte{fill}, 56))
	return img
}

func TestFactoryResetKeepsBootloaderAndCalibrationOnly(t *testing.T) {
	f := fake(t)
	seedSector15(f)
	boot := bytes.Repeat([]byte{0xB0}, 4096)
	f.Put(stlink.FlashBase, boot)
	f.Put(stlink.FlashBase+stlink.SectorSize, bytes.Repeat([]byte{0xA0}, 4096)) // app
	f.Put(stlink.Sector15, image(0x33)[:64])

	var saved []byte
	if err := open(t).FactoryReset(func(b []byte) error { saved = append([]byte(nil), b...); return nil }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, image(0x33)) {
		t.Fatal("the calibration area handed to keep is not what the board held")
	}
	if !bytes.Equal(f.At(stlink.FlashBase, len(boot)), boot) {
		t.Fatal("bootloader changed")
	}
	if !bytes.Equal(f.At(stlink.Sector15, stlink.CalAreaSize), image(0x33)) {
		t.Fatal("calibration area not written back")
	}
	for _, at := range []int{stlink.FlashBase + stlink.SectorSize, stlink.Sector15 + 0x2000, stlink.Sector15 + 0x4000, 0x081FFFE0} {
		if !bytes.Equal(f.At(at, 32), bytes.Repeat([]byte{0xFF}, 32)) {
			t.Fatalf("0x%X not erased", at)
		}
	}
	if !contains(f.Calls, "-e 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15") {
		t.Fatalf("not erased as sectors 1-15: %v", f.Calls)
	}
}

func TestFactoryResetErasesNothingWhenTheCopyIsNotSaved(t *testing.T) {
	f := fake(t)
	f.Put(stlink.Sector15, image(0x44)[:64])
	err := open(t).FactoryReset(func([]byte) error { return errors.New("disk full") })
	if err == nil {
		t.Fatal("went on without a saved copy")
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "-e") {
			t.Fatalf("erased without a saved copy: %s", c)
		}
	}
}

func TestFlashBootloaderLeavesSector15(t *testing.T) {
	f := fake(t)
	seedSector15(f)
	f.Put(stlink.Sector15, image(0x55)[:64])
	if err := open(t).FlashBootloader("boot.hex"); err == nil {
		t.Fatal("the fake has no boot.hex; the write should fail")
	}
	if !contains(f.Calls, "-e 0 1 2 3 4 5 6 7 8 9 10 11 12 13 14") {
		t.Fatalf("not erased as sectors 0-14: %v", f.Calls)
	}
	if !bytes.Equal(f.At(stlink.Sector15, 64), image(0x55)[:64]) {
		t.Fatal("sector 15 changed")
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "-w32") {
			t.Fatalf("reset the backup domain after a failed image write: %s", c)
		}
	}
}

// Decision 157: after the image, one call sets DBP (keeping PWR_CR1's other
// bits), pulses BDRST and resets the board.
func TestFlashBootloaderResetsBackupDomainAfterTheImage(t *testing.T) {
	f := fake(t)
	img := filepath.Join(t.TempDir(), "boot.hex")
	if err := os.WriteFile(img, bytes.Repeat([]byte{0xB0}, 256), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := open(t).FlashBootloader(img); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-c port=SWD freq=4000 mode=UR -e 0 1 2 3 4 5 6 7 8 9 10 11 12 13 14",
		"-c port=SWD freq=4000 mode=UR -w " + img + " -v",
		"-c port=SWD freq=4000 mode=UR -r32 0x58024800 0x4",
		"-c port=SWD freq=4000 mode=UR -w32 0x58024800 0xF000C100 -w32 0x58024470 0x10000 -w32 0x58024470 0x0 -rst",
	}
	if strings.Join(f.Calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(f.Calls, "\n"), strings.Join(want, "\n"))
	}
	if f.BackupResets != 1 || f.Regs[stlink.RccBDCR] != 0 {
		t.Fatalf("backup domain resets = %d, RCC_BDCR = 0x%X; want 1 and 0", f.BackupResets, f.Regs[stlink.RccBDCR])
	}
}

func TestFlashBootloaderStopsWhenPwrCR1CannotBeRead(t *testing.T) {
	f := fake(t)
	f.FailOn = "-r32"
	img := filepath.Join(t.TempDir(), "boot.hex")
	if err := os.WriteFile(img, []byte{0xB0}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := open(t).FlashBootloader(img); err == nil {
		t.Fatal("a failed PWR_CR1 read did not fail the operation")
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "-w32") {
			t.Fatalf("wrote registers without knowing PWR_CR1: %s", c)
		}
	}
}

func TestProgrammerErrorStopsTheOperation(t *testing.T) {
	f := fake(t)
	f.FailOn = "-e"
	if err := open(t).FactoryReset(func([]byte) error { return nil }); err == nil {
		t.Fatal("an erase error did not stop the factory reset")
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "-w") {
			t.Fatalf("wrote after a failed erase: %s", c)
		}
	}
}

func contains(calls []string, op string) bool {
	for _, c := range calls {
		if strings.HasSuffix(c, op) {
			return true
		}
	}
	return false
}

// A calibration area with blank words between its records comes back whole:
// CubeProgrammer erases a sector before every -w into it, so the used runs go
// in one write (PORTTOOL-FLOW.md C.3.5 「写回只写非空格子」).
func TestFactoryResetWritesBackEveryRunOfTheCalibrationArea(t *testing.T) {
	f := fake(t)
	cal := bytes.Repeat([]byte{0xFF}, stlink.CalAreaSize)
	copy(cal[0:], bytes.Repeat([]byte{0x11}, 64))
	copy(cal[1024:], bytes.Repeat([]byte{0x22}, 32))
	copy(cal[stlink.CalAreaSize-32:], bytes.Repeat([]byte{0x33}, 32))
	f.Put(stlink.Sector15, cal)

	if err := open(t).FactoryReset(func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.At(stlink.Sector15, stlink.CalAreaSize), cal) {
		t.Fatal("the calibration area did not come back whole")
	}
}
