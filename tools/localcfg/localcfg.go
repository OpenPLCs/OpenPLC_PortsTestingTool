// Package localcfg reads tools/local.json, this machine's tool paths, which
// `start.sh find-tools` writes (decision 144). It is the only reader:
// tools/ptbuild and the host tests under TestCase/ all go through it.
package localcfg

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"PortTool/src/stlink"
)

// FindRepo walks up from the working directory to the go.mod of module PortTool.
func FindRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil &&
			strings.HasPrefix(strings.TrimSpace(string(b)), "module PortTool") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("not inside the PortTool repository (no go.mod of module PortTool above the working directory)")
		}
		dir = parent
	}
}

// Path is tools/local.json under the repository root.
func Path(repo string) string { return filepath.Join(repo, "tools", "local.json") }

// Load returns every key of tools/local.json; a missing or unreadable file reads as empty.
func Load(repo string) map[string]string {
	out := map[string]string{}
	if b, err := os.ReadFile(Path(repo)); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// The CubeIDE plugins the tools come from; their names carry a version, so
// they are globbed and the newest wins.
const (
	PluginGNU = "com.st.stm32cube.ide.mcu.externaltools.gnu-tools-for-stm32.*"
)

// PluginProgrammer is the CubeProgrammer plugin of this platform.
func PluginProgrammer() string {
	plat := "linux64"
	switch runtime.GOOS {
	case "windows":
		plat = "win32"
	case "darwin":
		plat = "macos64"
	}
	return "com.st.stm32cube.ide.mcu.externaltools.cubeprogrammer." + plat + "_*"
}

// CubeTool is tool (no .exe) inside the CubeIDE install local.json names
// (CUBEIDE), from the newest plugin matching plugin; "" when there is none.
// The one place tools/ptbuild and the board tests under TestCase/ look inside
// CubeIDE.
func CubeTool(cfg map[string]string, plugin, tool string) string {
	if cfg["CUBEIDE"] == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	hits, _ := filepath.Glob(filepath.Join(cfg["CUBEIDE"], "STM32CubeIDE", "plugins", plugin, "tools", "bin", tool))
	if len(hits) == 0 {
		return ""
	}
	sort.Strings(hits)
	return hits[len(hits)-1]
}

// ProgrammerCLI is the STM32_Programmer_CLI the build and the board tests use:
// the one inside CubeIDE, else a standalone CubeProgrammer where the panel
// looks (stlink.Find); "" when neither. Callers set stlink.CLI to it, so every
// ST-Link action then goes through src/stlink with it.
func ProgrammerCLI(cfg map[string]string) string {
	if hit := CubeTool(cfg, PluginProgrammer(), "STM32_Programmer_CLI"); hit != "" {
		return hit
	}
	p, _ := stlink.Find()
	return p
}

// HostPlatform is this machine's folder name under Output/bin/: windows,
// linux, darwin, or darwin-arm64 (an Apple-silicon Mac).
func HostPlatform() string {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		return "darwin-arm64"
	}
	return runtime.GOOS
}

// BinDir is where `start.sh tool` puts the PortTool for platform plat ("" is
// this machine's), the one a person runs on the bench.
func BinDir(repo, plat string) string {
	if plat == "" {
		plat = HostPlatform()
	}
	return filepath.Join(repo, "Output", "bin", plat)
}

// SWDRecord is the bench PortTool's record of each ST-Link's SWD clock (src/stlink
// freq.go): the build's flash and the board tests look a probe's clock up there,
// the same record the panel keeps.
func SWDRecord(repo string) string { return filepath.Join(BinDir(repo, ""), "stlink_swd.json") }
