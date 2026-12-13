//go:build darwin

package stlinkusb

// macOS has no cgo-free USB backend here; the caller falls back to
// STM32_Programmer_CLI (src/stlink). See PORTTOOL-FLOW.md C.3.5.

const supported = false

func openers() ([]func() (transport, error), error) { return nil, ErrUnsupported }
