package ptpanel

import (
	"os"
	"path/filepath"
)

// dataDir is the folder PortTool keeps its per-machine panel state in:
// stations.json, the page memory, the port map, the stage config and the run
// logs. It is the folder of the running exe, so a delivered copy keeps its own
// files beside itself. PORTTOOL_DATA_DIR overrides it, so a test instance
// writes to a throwaway folder and never changes the delivered stations.json
// (station 1's control port got changed by a test run in the past; decision
// 214). The override is created if missing.
//
// This is not the serial-port singleton and not a UI switch: it only moves
// where files are written. The shipped fixture image and the plans/ templates/
// folders that ship with the exe keep using the exe's own folder.
func dataDir() string {
	if d := os.Getenv("PORTTOOL_DATA_DIR"); d != "" {
		_ = os.MkdirAll(d, 0o755)
		return d
	}
	return exeDirDefault()
}

// exeDirDefault is where state lives when PORTTOOL_DATA_DIR is not set: beside
// the exe. A test instance (decision 214) must be given a data directory, so it
// never falls back to this and never writes a person's stations.json.
func exeDirDefault() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

// hasOwnDataDir reports whether PORTTOOL_DATA_DIR was set, which a test instance
// requires so it keeps its state off the delivered folder.
func hasOwnDataDir() bool { return os.Getenv("PORTTOOL_DATA_DIR") != "" }

// osGetpid is this process's id, shown in the test instance's console banner.
func osGetpid() int { return os.Getpid() }
