package stlink

import (
	"fmt"
	"strings"
)

// Probe is one ST-Link the programmer can see.
type Probe struct {
	SN    string `json:"sn"`
	FW    string `json:"fw"`
	Board string `json:"board"`
	// Target is the UID of the chip this probe is wired to, read without a
	// reset (ReadUID); empty with TargetErr set when none answered (no board,
	// board unpowered, probe busy elsewhere). It tells two probes apart.
	Target    string `json:"target,omitempty"`
	TargetErr string `json:"target_err,omitempty"`
	// Volts is the target voltage this probe reads, and Powered whether the board
	// behind it is powered (> 1.5 V). Filled by the stlinkusb path (conn.go); the
	// CLI fallback leaves them zero/false. Decision 218.
	Volts   float64 `json:"volts,omitempty"`
	Powered bool    `json:"powered,omitempty"`
	// NoAnswer: the probe itself did not answer - stuck, not unpowered (decision 232).
	NoAnswer bool `json:"noanswer,omitempty"`
}

// ListProbes asks STM32_Programmer_CLI which ST-Links are plugged in. Read
// only: it touches no board. An empty list with a nil error means none.
// $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.6, "连接区".
func ListProbes() ([]Probe, error) {
	cli, err := Find()
	if err != nil {
		return nil, err
	}
	out, err := exclusive(func() (string, error) { return Run(cli, "--list", "st") })
	probes := parseProbes(out)
	// The CLI may exit non-zero when nothing is plugged in, so an error only
	// counts when the output never reached the ST-Link section.
	if err != nil && len(probes) == 0 && !strings.Contains(out, "STLink Interface") {
		return nil, fmt.Errorf("STM32_Programmer_CLI --list st: %v\n%s", err, lastLines(out, 4))
	}
	return probes, nil
}

// parseProbes reads the "STLink Interface" section only: the UART section
// repeats each probe's SN under its virtual COM port.
func parseProbes(out string) []Probe {
	var probes []Probe
	in := false
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "=====") {
			in = strings.Contains(line, "STLink Interface")
			continue
		}
		if !in {
			continue
		}
		if strings.HasPrefix(line, "ST-Link Probe") {
			probes = append(probes, Probe{})
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok || len(probes) == 0 {
			continue
		}
		p := &probes[len(probes)-1]
		val = strings.TrimSpace(val)
		switch strings.TrimSpace(key) {
		case "ST-LINK SN":
			p.SN = val
		case "ST-LINK FW":
			p.FW = val
		case "Board Name":
			p.Board = val
		}
	}
	return probes
}
