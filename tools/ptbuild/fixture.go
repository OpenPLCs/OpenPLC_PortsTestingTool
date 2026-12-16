package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// The fixture image is the bootloader project built with one extra symbol and
// its own linker script, both on the command line only, so a build from inside
// the IDE stays a bootloader build. It runs on a copy of $BOOT under
// Output/build/fixture/; only the images and VERSION are kept, in
// Output/fixture/ (decision 86).
//
// A variant (a hardware revision under test, say the KNX TX circuit that idles
// high) is the same build with extra symbols: start.sh fixture --define
// KNX_TX_IDLE_HIGH=1 --out Output/fixture-txhigh. It goes to its own folder,
// never Output/fixture/ (what start.sh flash and deliver take by default), its
// VERSION says which variant it is ("0.19.3 txhigh"), BUILD.txt lists the
// symbols and the $BOOT commit, and it leaves the simulated board alone.

const (
	fixtureProject = "OpenPLC_BootLoader/Debug"
	toolLD         = "STM32H743IIKX_FLASH_PORTTOOL.ld"
	bootLD         = "STM32H743IIKX_FLASH.ld"
	// The #warning the fixture image must carry (decision 14).
	toolMarker = "PORTTOOL_ENABLE=1: this image is the hardware test tool"
)

var fixtureImages = []string{"OpenPLC_BootLoader.elf", "OpenPLC_BootLoader.bin",
	"OpenPLC_BootLoader.hex", "OpenPLC_BootLoader.map"}

// Warnings that follow from a deliberate design choice in $BOOT, matched on an
// exact substring. See $PROD/docs/modules/M1/FLASHBOOT.md
var knownWarnings = []string{"LOAD segment with RWX permissions"}

func fixtureDir() string { return filepath.Join(repo, "Output", "fixture") }

// fixtureOpts is one fixture build: where the images go, the extra symbols, and
// whether the simulated board is rebuilt after it.
type fixtureOpts struct {
	Out     string   // absolute
	Defines []string // NAME=VALUE, beyond PORTTOOL_ENABLE=1
	Tag     string   // "" for the shipped build; the variant's name otherwise
	Sim     bool
}

var defineRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*=[A-Za-z0-9_]+$`)

// newFixtureOpts checks start.sh fixture's flags. Without --define it is the
// shipped build, into Output/fixture/ unless --out says otherwise. With one,
// --out is required and may not be Output/fixture/: a variant must never stand
// where flash and deliver look for the shipped image. The variant's tag is
// the folder name without a "fixture-" prefix.
func newFixtureOpts(defines []string, out string, noSim bool) (fixtureOpts, error) {
	o := fixtureOpts{Out: fixtureDir(), Sim: !noSim}
	if out != "" {
		o.Out = repoPath(out)
	}
	for _, d := range defines {
		if !defineRe.MatchString(d) {
			return o, fmt.Errorf("--define %q: write NAME=VALUE (NAME in capitals, VALUE letters, digits, _)", d)
		}
		if strings.HasPrefix(d, "PORTTOOL_ENABLE=") {
			return o, errors.New("--define PORTTOOL_ENABLE: every fixture build sets it already")
		}
		o.Defines = append(o.Defines, d)
	}
	if len(o.Defines) == 0 {
		return o, nil
	}
	if out == "" {
		return o, errors.New("--define builds a variant: name its folder with --out, e.g. --out Output/fixture-txhigh (Output/fixture/ stays the shipped image)")
	}
	if samePath(o.Out, fixtureDir()) {
		return o, errors.New("--out Output/fixture is the shipped image's folder: give the variant its own, e.g. Output/fixture-txhigh")
	}
	o.Tag = strings.TrimPrefix(filepath.Base(o.Out), "fixture-")
	o.Sim = false // the simulated board is the shipped firmware's
	return o, nil
}

// repoPath is a command-line folder: relative ones are under the repository
// root (start.sh runs from there anyway).
func repoPath(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(repo, filepath.FromSlash(p))
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// variantVersion is what VERSION says: the firmware's own version, and the
// variant's tag after a space when it is one.
func variantVersion(v, tag string) string {
	if tag == "" {
		return v
	}
	return v + " " + tag
}

func cubeIDEExe(cfg map[string]string) string {
	if cfg["CUBEIDE"] == "" {
		return ""
	}
	name := "stm32cubeide"
	if runtime.GOOS == "windows" {
		name = "stm32cubeidec.exe"
	}
	return filepath.Join(cfg["CUBEIDE"], "STM32CubeIDE", name)
}

func buildFixture(o fixtureOpts) error {
	cfg := loadLocal()
	if err := require("build the fixture firmware",
		cfgNeed(cfg, "BOOT_REPO"),
		need{"CUBEIDE", cubeIDEExe(cfg), "STM32CubeIDE install root: its headless launcher builds the firmware"},
		need{"git", lookPath("git"), "git on PATH: lists $BOOT's files to copy"}); err != nil {
		return err
	}
	if o.Tag != "" {
		section("fixture firmware, variant " + o.Tag + " (" + strings.Join(o.Defines, " ") + ")")
	} else {
		section("fixture firmware")
	}
	// A failed build must not leave the last image behind to be flashed.
	if err := os.RemoveAll(o.Out); err != nil {
		return err
	}
	work := filepath.Join(repo, "Output", "build", filepath.Base(o.Out))
	defer os.RemoveAll(work)
	project, err := copyBoot(cfg["BOOT_REPO"], work)
	if err != nil {
		return err
	}
	if err := compileFixture(cubeIDEExe(cfg), work, project, o.Defines); err != nil {
		return err
	}
	if err := keepImages(project, o, bootCommit(cfg["BOOT_REPO"])); err != nil {
		return err
	}
	if !o.Sim {
		fmt.Println("  the simulated board was left as it is")
		return nil
	}
	// The simulated board compiles the same sources: a firmware change otherwise
	// leaves the panel and T4-02 on a stale one. Only warns, since it needs a
	// host compiler the firmware build does not.
	if err := buildSim(hostPlatform(), false); err != nil {
		warn("the simulated board was not rebuilt (" + err.Error() + ") - T4-02 will use the old one")
	}
	return nil
}

// bootCommit is $BOOT's HEAD, with "+dirty" when the copied tree differs from it.
func bootCommit(boot string) string {
	out, err := exec.Command("git", "-C", boot, "rev-parse", "--short=12", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	c := strings.TrimSpace(string(out))
	if st, err := exec.Command("git", "-C", boot, "status", "--porcelain").Output(); err == nil && len(strings.TrimSpace(string(st))) > 0 {
		c += "+dirty"
	}
	return c
}

// copyBoot copies $BOOT's working tree (tracked + untracked, minus ignored).
func copyBoot(boot, work string) (string, error) {
	if err := os.RemoveAll(work); err != nil {
		return "", err
	}
	out, err := exec.Command("git", "-C", boot, "ls-files", "-z", "-co", "--exclude-standard").Output()
	if err != nil {
		return "", fmt.Errorf("git ls-files in %s: %v", boot, err)
	}
	project := filepath.Join(work, "OpenPLC_BootLoader")
	for _, name := range strings.Split(string(out), "\x00") {
		if name == "" {
			continue
		}
		src := filepath.Join(boot, filepath.FromSlash(name))
		if st, err := os.Stat(src); err != nil || st.IsDir() {
			continue
		}
		dst := filepath.Join(project, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", err
		}
		if err := copyFile(src, dst); err != nil {
			return "", err
		}
	}
	return project, nil
}

var (
	makeErrRe  = regexp.MustCompile(`(?m)^make:.*Error \d+`)
	compileErr = regexp.MustCompile(`(?m):\d+:\d+: error:`)
	errLineRe  = regexp.MustCompile(`error:|Error \d+|overflowed`)
	finishedRe = regexp.MustCompile(`Build Finished\. (\d+) errors?, (\d+) warnings?`)
)

func compileFixture(ide, work, project string, defines []string) error {
	argv := []string{"--launcher.suppressErrors", "-nosplash",
		"-application", "org.eclipse.cdt.managedbuilder.core.headlessbuild",
		"-data", filepath.Join(work, "workspace"), "-import", project,
		"-D", "PORTTOOL_ENABLE=1", "-E", "PLC_LD_SCRIPT=" + toolLD}
	for _, d := range defines {
		argv = append(argv, "-D", d)
	}
	// Clean: objects from a bootloader build are on disk and make does not
	// know the macro changed.
	argv = append(argv, "-cleanBuild", fixtureProject)
	fmt.Println("  building headless in " + work + " ...")
	b, _ := exec.Command(ide, argv...).CombinedOutput()
	out := string(b)

	if makeErrRe.MatchString(out) || compileErr.MatchString(out) {
		fail("the build failed")
		for _, line := range strings.Split(out, "\n") {
			if errLineRe.MatchString(line) {
				fmt.Println("    " + strings.TrimRight(line, "\r"))
			}
		}
		return fmt.Errorf("the fixture firmware did not build")
	}
	fin := finishedRe.FindAllStringSubmatch(out, -1)
	if fin == nil {
		tail := out
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		fmt.Println(tail)
		return fmt.Errorf("the build never reported finishing")
	}
	errs, warns := fin[len(fin)-1][1], fin[len(fin)-1][2]
	if errs != "0" {
		return fmt.Errorf("%s errors", errs)
	}
	if strings.Contains(strings.ReplaceAll(out, `"`, ""), "-T"+bootLD) || strings.Contains(out, " "+bootLD) {
		return fmt.Errorf("the linker was given %s, not %s - check the PLC_LD_SCRIPT default in .settings/org.eclipse.cdt.core.prefs", bootLD, toolLD)
	}
	if !strings.Contains(out, toolLD) {
		return fmt.Errorf("no linker line names %s - did PLC_LD_SCRIPT expand? See $PROD/docs/build/CUBEMX-RULES.md", toolLD)
	}
	ok("linked against " + toolLD)
	if !strings.Contains(out, toolMarker) {
		// The symbol did not reach the compiler: what was built is a bootloader.
		return fmt.Errorf("the PORTTOOL_ENABLE marker is not in the build log")
	}
	for _, d := range defines {
		// Every compile line carries the IDE's symbols; one without it means the
		// variant silently came out as the shipped build.
		if !strings.Contains(out, "-D"+d) && !strings.Contains(out, `-D"`+d+`"`) {
			return fmt.Errorf("-D%s is not on the compiler lines in the build log", d)
		}
		ok("compiled with -D" + d)
	}
	expected := 1
	for _, line := range strings.Split(out, "\n") {
		for _, k := range knownWarnings {
			if strings.Contains(line, k) {
				expected++
				break
			}
		}
	}
	if n, _ := strconv.Atoi(warns); n > expected {
		warn(fmt.Sprintf("%s warnings (expected %d)", warns, expected))
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "warning:") && !strings.Contains(line, toolMarker) && !containsAny(line, knownWarnings) {
				fmt.Println("    " + strings.TrimRight(line, "\r"))
			}
		}
	} else {
		ok(fmt.Sprintf("0 errors, %s warning(s) - as expected", warns))
	}
	var missing []string
	for _, n := range fixtureImages {
		if !exists(filepath.Join(project, "Debug", n)) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("not produced: %s", strings.Join(missing, ", "))
	}
	return nil
}

func containsAny(s string, subs []string) bool {
	for _, k := range subs {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// keepImages moves the images and the firmware's version into o.Out, and for a
// variant BUILD.txt: its symbols and the $BOOT commit it came from.
func keepImages(project string, o fixtureOpts, commit string) error {
	dst := o.Out
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, n := range fixtureImages {
		if err := copyFile(filepath.Join(project, "Debug", n), filepath.Join(dst, n)); err != nil {
			return err
		}
	}
	v := variantVersion(fixtureSourceVersion(project), o.Tag)
	if err := os.WriteFile(filepath.Join(dst, "VERSION"), []byte(v), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "BUILD.txt"), []byte(buildInfo(v, o, commit)), 0o644); err != nil {
		return err
	}
	section("built")
	for _, n := range fixtureImages {
		product(filepath.Join(dst, n))
	}
	product(filepath.Join(dst, "VERSION"))
	product(filepath.Join(dst, "BUILD.txt"))
	// No size limit: ST-Link writes it whole, IAP never carries it.
	ok("fixture firmware " + v)
	return nil
}

// buildInfo is BUILD.txt: what this folder's image is and where it came from.
func buildInfo(v string, o fixtureOpts, commit string) string {
	defs := "PORTTOOL_ENABLE=1"
	for _, d := range o.Defines {
		defs += " " + d
	}
	return "version  " + v + "\n" +
		"defines  " + defs + "\n" +
		"boot     " + commit + "\n"
}
