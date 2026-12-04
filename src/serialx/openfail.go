package serialx

// Why opening a port failed, told apart by the error code the OS returns, not
// by matching its (localized) message text (decision 214, the COM3 incident
// 2026-12-04). The panel words "in use" apart from "cannot open" from this.

import (
	"errors"
	"io/fs"

	"go.bug.st/serial"
)

// OpenFail is the kind of open failure.
type OpenFail int

const (
	OpenOK     OpenFail = iota // no error
	OpenOther                  // some other open error
	OpenInUse                  // another program holds it: access denied / busy
	OpenNoPort                 // the port does not exist (unplugged / vanished)
)

// ErrPortInUse and ErrPortNotFound let a caller or a test stand in for the two
// cases without a real OS error; ClassifyOpen recognises them first.
var (
	ErrPortInUse    = errors.New("serial port in use")
	ErrPortNotFound = errors.New("serial port not found")
)

// ClassifyOpen maps an error from Open (or the panel's Open seam) to its kind.
// It reads go.bug.st's PortError code (which the platform layer sets from
// ERROR_ACCESS_DENIED / ERROR_FILE_NOT_FOUND on Windows and EBUSY / EACCES /
// ENOENT on unix), the standard fs sentinels, and the two sentinels above.
func ClassifyOpen(err error) OpenFail {
	if err == nil {
		return OpenOK
	}
	if errors.Is(err, ErrPortInUse) {
		return OpenInUse
	}
	if errors.Is(err, ErrPortNotFound) {
		return OpenNoPort
	}
	var pe *serial.PortError
	if errors.As(err, &pe) {
		switch pe.Code() {
		case serial.PortBusy, serial.PermissionDenied:
			return OpenInUse
		case serial.PortNotFound:
			return OpenNoPort
		}
		return OpenOther
	}
	// Raw errno paths: go.bug.st returns a bare errno for ENOENT, and EACCES
	// maps to fs.ErrPermission. EBUSY has no fs sentinel but go.bug.st already
	// wraps it as PortBusy above, so it never reaches here bare.
	if errors.Is(err, fs.ErrPermission) {
		return OpenInUse
	}
	if errors.Is(err, fs.ErrNotExist) {
		return OpenNoPort
	}
	return OpenOther
}
