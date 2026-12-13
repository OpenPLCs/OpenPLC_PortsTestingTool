package lineenv

import (
	"flag"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"PortTool/src/stlink"
	"PortTool/tools/localcfg"
)

// SWDKHz is --swd-khz: the SWD clock for this run only. 0 (the default) is
// the probe's own record, the one the bench panel keeps (src/stlink freq.go,
// localcfg.SWDRecord); nothing here holds a clock of its own.
var SWDKHz = flag.Int("swd-khz", 0, "SWD clock in kHz for this run only (1000, 4000, 8000); default: the ST-Link's record in Output/bin/<this machine>/stlink_swd.json")

// UseProgrammer points src/stlink at the CLI tools/local.json leads to and at
// the bench panel's record of each probe's clock. Call it after flag.Parse,
// before the first ST-Link action.
func UseProgrammer() {
	if repo, err := localcfg.FindRepo(); err == nil {
		stlink.RecordFile = localcfg.SWDRecord(repo)
		if cli := localcfg.ProgrammerCLI(localcfg.Load(repo)); cli != "" {
			stlink.CLI = cli
		}
	}
}

// OpenProbe is the probe sn at its recorded clock, or at --swd-khz.
func OpenProbe(sn string) (stlink.Programmer, error) {
	UseProgrammer()
	p, err := stlink.OpenSN(sn)
	if err == nil && *SWDKHz != 0 {
		p = p.WithKHz(*SWDKHz)
	}
	return p, err
}

// SWD reads words from a running board without halting or resetting it,
// through src/stlink like every other ST-Link action.
type SWD struct {
	p stlink.Programmer
}

func NewSWD(sn string) (*SWD, error) {
	p, err := OpenProbe(sn)
	if err != nil {
		return nil, err
	}
	return &SWD{p: p}, nil
}

// Read returns n words from addr; false when the board did not answer.
func (s *SWD) Read(addr uint32, n int) ([]uint32, bool) {
	b, err := s.p.ReadLive(int(addr), 4*n)
	if err != nil {
		return nil, false
	}
	return stlink.Words(b), true
}

// Symbols finds the addresses of names in the elf; with file set, only the
// file-local ones from that source file (statics share names across files).
func Symbols(elf, file string, names ...string) (map[string]uint32, error) {
	nm := cubeTool("arm-none-eabi-nm")
	if nm == "" {
		return nil, fmt.Errorf("arm-none-eabi-nm not found in the CubeIDE that tools/local.json names")
	}
	out, err := exec.Command(nm, "-l", elf).Output()
	if err != nil {
		return nil, fmt.Errorf("nm %s: %v", elf, err)
	}
	return parseSymbols(string(out), file, names)
}

func parseSymbols(out, file string, names []string) (map[string]uint32, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	got := map[string]uint32{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimSpace(l))
		if len(f) < 3 || !want[f[2]] {
			continue
		}
		if file != "" && (len(f) < 4 || !strings.Contains(filepath.ToSlash(f[3]), "/"+file+":")) {
			continue
		}
		v, err := strconv.ParseUint(f[0], 16, 32)
		if err == nil {
			got[f[2]] = uint32(v)
		}
	}
	for _, n := range names {
		if _, ok := got[n]; !ok {
			return nil, fmt.Errorf("symbol %s (%s) not in the elf", n, file)
		}
	}
	return got, nil
}

func cubeTool(tool string) string {
	repo, err := localcfg.FindRepo()
	if err != nil {
		return ""
	}
	return localcfg.CubeTool(localcfg.Load(repo), localcfg.PluginGNU, tool)
}
