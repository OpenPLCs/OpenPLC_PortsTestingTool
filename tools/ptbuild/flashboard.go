package main

// start.sh flash / start.sh erase: one command that writes (or wipes) a board
// over SWD with everything learned on the bench built in, so nobody steps into
// the same holes again. It reuses PortTool's own code - the same functions the
// panel's 第二步 calls - so the command line and the panel cannot drift apart:
//
//   - which ST-Link: our own USB code lists every probe with the board behind it
//     (voltage, chip UID). --sn picks one; without it the only powered board is
//     used, and two powered boards are refused with both listed (one probe wired
//     to board A while you meant board B is the mistake this prevents).
//   - not powered: stop, say so (the CLI would retry for a minute).
//   - BOR: set to 3 if it is not (decision 218), before anything else.
//   - SWD clock: the one recorded for this probe (src/stlink freq.go; the
//     panel keeps the record), --freq for this run only.
//   - nothing else touches the probe while ST's tool works: every src/stlink
//     operation holds the probes itself (stlinkusb.Lock).
//   - already the image: nothing is written unless --force. "The image" is the
//     one being flashed, compared byte for byte with the chip, so a variant
//     (--image Output/fixture-txhigh, same version number) is still written
//     over the shipped build and the other way round.
//   - --image DIR flashes another fixture build's folder (a variant from
//     start.sh fixture --define ... --out DIR) the same way; default
//     Output/fixture/.
//   - after writing: the chip is read back and compared with the image, so
//     "flashed" means the board really carries it.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
	"PortTool/tools/localcfg"
)

// pickProbe lists the probes and returns the one to use: sn when given, else the
// only one with a powered board behind it.
func pickProbe(sn string) (stlinkusb.Probe, error) {
	probes, err := stlinkusb.List()
	if err != nil {
		return stlinkusb.Probe{}, fmt.Errorf("could not list the ST-Links: %v", err)
	}
	if len(probes) == 0 {
		return stlinkusb.Probe{}, errors.New("no ST-Link is plugged in")
	}
	fmt.Println("  ST-Links:")
	for _, p := range probes {
		state := "board not powered"
		if p.Powered {
			state = "board " + p.Target
		}
		fmt.Printf("    %s  %.2f V  %s\n", p.SN, p.Volts, state)
	}
	if sn != "" {
		for _, p := range probes {
			if strings.EqualFold(p.SN, sn) {
				return p, nil
			}
		}
		return stlinkusb.Probe{}, fmt.Errorf("no ST-Link with serial %s is plugged in", sn)
	}
	var powered []stlinkusb.Probe
	for _, p := range probes {
		if p.Powered {
			powered = append(powered, p)
		}
	}
	switch len(powered) {
	case 0:
		return stlinkusb.Probe{}, errors.New("no board behind any ST-Link is powered - power it and run again")
	case 1:
		return powered[0], nil
	}
	return stlinkusb.Probe{}, errors.New("more than one board is powered - name the ST-Link with --sn <serial> (see the list above)")
}

// fixtureImage is the fixture image in dir (Output/fixture/ or a variant's
// folder), its main flash segment (what a chip is compared with) and version.
func fixtureImage(dir string) (hexPath string, seg []byte, version string, err error) {
	hexPath = filepath.Join(dir, "OpenPLC_BootLoader.hex")
	data, err := os.ReadFile(hexPath)
	if err != nil {
		build := "start.sh fixture"
		if !samePath(dir, fixtureDir()) {
			build = "start.sh fixture --define NAME=VALUE --out " + dir
		}
		return "", nil, "", fmt.Errorf("no fixture image (%s) - build it first: %s", hexPath, build)
	}
	seg, err = stlinkusb.PrimarySegment(data, stlinkusb.FlashBase, stlinkusb.FlashSize)
	if err != nil {
		return "", nil, "", fmt.Errorf("could not read %s: %v", hexPath, err)
	}
	v, _ := os.ReadFile(filepath.Join(dir, "VERSION"))
	version = strings.TrimSpace(string(v))
	if version == "" {
		version = "(no VERSION file)"
	}
	return hexPath, seg, version, nil
}

func useCLI() error {
	cli := localcfg.ProgrammerCLI(loadLocal())
	if cli == "" {
		return errors.New("STM32_Programmer_CLI not found - install STM32CubeProgrammer (or set CUBEIDE in tools/local.json)")
	}
	stlink.CLI = cli
	return nil
}

// runKHz is --freq: the SWD clock for this run only; 0 is the probe's record.
var runKHz int

// openProbe is the probe sn at its recorded clock, or at --freq.
func openProbe(sn string) (stlink.Programmer, error) {
	p, err := stlink.OpenSN(sn)
	if err == nil && runKHz != 0 {
		p = p.WithKHz(runKHz)
	}
	return p, err
}

// flashBoard writes the fixture image in dir (Output/fixture/ unless --image)
// to the chosen board.
func flashBoard(dir, sn string, force bool) error {
	if !stlinkusb.Supported() {
		return errors.New("this system has no built-in ST-Link USB support (macOS): flash from Windows or Linux")
	}
	section("flash the fixture firmware over SWD")
	hexPath, seg, version, err := fixtureImage(dir)
	if err != nil {
		return err
	}
	if err := useCLI(); err != nil {
		return err
	}
	p, err := pickProbe(sn)
	if err != nil {
		return err
	}
	if !p.Powered {
		return fmt.Errorf("the board behind %s is not powered (%.2f V) - power it and run again", p.SN, p.Volts)
	}
	fmt.Printf("  using %s, board %s\n", p.SN, p.Target)

	bor, err := stlinkusb.EnsureBOR(p.SN)
	switch {
	case err != nil:
		return fmt.Errorf("could not set BOR to 3: %v", err)
	case bor.Changed:
		ok(fmt.Sprintf("BOR set from level %d to 3", bor.LevBefore))
	default:
		ok("BOR is 3")
	}

	before, err := stlinkusb.Detect(p.SN, seg)
	if err != nil {
		return fmt.Errorf("could not read the chip: %v", err)
	}
	fmt.Printf("  on the chip now: %s\n", before.Class)
	if before.Class == stlinkusb.ClassShipped && !force {
		ok("already this image, fixture firmware " + version + " - nothing written (--force writes it anyway)")
		return nil
	}

	prog, err := openProbe(p.SN)
	if err == nil {
		fmt.Printf("  writing %s (STM32_Programmer_CLI, SWD %d kHz) ...\n", hexPath, prog.KHz())
		err = prog.FlashFixture(hexPath) // holds every probe while ST's tool runs
	}
	if err != nil {
		return fmt.Errorf("flashing failed:\n%v", err)
	}
	after, err := stlinkusb.Detect(p.SN, seg)
	if err != nil {
		return fmt.Errorf("flashed, but the chip could not be read back: %v", err)
	}
	if after.Class != stlinkusb.ClassShipped {
		return fmt.Errorf("flashed, but the chip does not match the image (%s)", after.Class)
	}
	ok("flashed and read back: fixture firmware " + version + ", board " + after.UID)
	return nil
}

// eraseBoard wipes the whole flash (both banks, the calibration sector too) of
// the chosen board. --yes is required: nothing is kept.
func eraseBoard(sn string, yes bool) error {
	if !stlinkusb.Supported() {
		return errors.New("this system has no built-in ST-Link USB support (macOS): erase from Windows or Linux")
	}
	section("erase the whole flash over SWD")
	if err := useCLI(); err != nil {
		return err
	}
	p, err := pickProbe(sn)
	if err != nil {
		return err
	}
	if !p.Powered {
		return fmt.Errorf("the board behind %s is not powered (%.2f V)", p.SN, p.Volts)
	}
	if !yes {
		return fmt.Errorf("this wipes all of board %s's flash, calibration included - run again with --yes", p.Target)
	}
	prog, err := openProbe(p.SN)
	if err == nil {
		err = prog.EraseAll() // holds every probe while ST's tool runs
	}
	if err != nil {
		return fmt.Errorf("erase failed:\n%v", err)
	}
	r, err := stlinkusb.Detect(p.SN, make([]byte, 4))
	if err != nil || r.Class != stlinkusb.ClassBlank {
		return fmt.Errorf("erased, but the chip does not read blank (%v %v)", r.Class, err)
	}
	ok("board " + p.Target + " erased (both banks)")
	return nil
}
