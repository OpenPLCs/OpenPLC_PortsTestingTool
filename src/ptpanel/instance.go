package ptpanel

// Only one PortTool panel may serve on a machine at a time, wherever its exe
// sits (decision 214, the two-panel COM3 incident 2026-12-04). Two panels fight
// over the serial ports, and two from the same folder also over stations.json /
// porttool_pagememo.json / porttool_ports.json. The guard is an OS-level lock,
// per user session: a named mutex on Windows, a flocked file on unix (see
// instance_windows.go / instance_unix.go). It is held by a live process and
// released by the OS the moment that process ends, so a crash never leaves it
// stuck. The holder also records its address so a second start can open a
// browser at the panel already running instead of starting a rival.

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// singletonLockName and singletonAddrFile let tests point the lock and the
// address record at throwaway places; empty means the per-user defaults.
var (
	singletonLockName = ""
	singletonAddrFile = ""
)

func lockName() string {
	if singletonLockName != "" {
		return singletonLockName
	}
	return defaultLockName()
}

// acquireSingleton tries to become the one PortTool panel on this machine. When
// it succeeds it returns held=true and a release to call on exit. When another
// panel already holds the lock it returns held=false and, when the running
// panel still answers, its address so the caller can point a browser at it.
func acquireSingleton() (release func(), otherAddr string, held bool) {
	rel, ok := osSingletonLock(lockName())
	if ok {
		return rel, "", true
	}
	return func() {}, runningPanelAddr(), false
}

func panelAddrPath() string {
	if singletonAddrFile != "" {
		return singletonAddrFile
	}
	if dir, err := os.UserConfigDir(); err == nil {
		d := filepath.Join(dir, "PortTool")
		if os.MkdirAll(d, 0o755) == nil {
			return filepath.Join(d, "panel.addr")
		}
	}
	return filepath.Join(os.TempDir(), "porttool_panel.addr")
}

// recordPanelAddr saves this panel's address for a later start to point at.
func recordPanelAddr(addr string) { _ = os.WriteFile(panelAddrPath(), []byte(addr), 0o644) }

// clearPanelAddr removes the record on a clean exit.
func clearPanelAddr() { _ = os.Remove(panelAddrPath()) }

// runningPanelAddr returns the address of a recorded panel that still answers,
// or "" when there is none. A record a crash left behind, whose address no
// longer answers, reads as absent: the OS lock, not this file, decides whether
// a panel is live, so a stale record never blocks a start or misleads.
func runningPanelAddr() string {
	b, err := os.ReadFile(panelAddrPath())
	if err != nil || len(b) == 0 {
		return ""
	}
	addr := strings.TrimSpace(string(b))
	if addr == "" {
		return ""
	}
	c := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := c.Get(addr)
	if err != nil {
		return ""
	}
	_ = resp.Body.Close()
	return addr
}
