//go:build !windows

package ptpanel

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// defaultLockName is a file in the per-user config dir; the flock on it is the
// one-panel-per-user guard (decision 214). The lock is on the open file, so the
// kernel drops it the moment the process ends - a crash leaves the file but not
// the lock.
func defaultLockName() string {
	if d, err := os.UserConfigDir(); err == nil {
		dd := filepath.Join(d, "PortTool")
		if os.MkdirAll(dd, 0o755) == nil {
			return filepath.Join(dd, "panel.lock")
		}
	}
	return filepath.Join(os.TempDir(), "porttool_panel.lock")
}

// osSingletonLock takes a non-blocking exclusive flock. Success means this
// process is the one panel; release unlocks and closes. A lock already held by
// another process fails at once (LOCK_NB) and we report we did not get it.
func osSingletonLock(path string) (func(), bool) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return func() {}, true // cannot make the lock file: do not block the one panel
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return func() {}, false
	}
	return func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN); _ = f.Close() }, true
}
