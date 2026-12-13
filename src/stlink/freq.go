package stlink

// The SWD clock belongs to one probe and its wiring, not to the PC: on
// 2026-12-12 one STLINK-V3MINIE read the board only at 1 MHz while another
// flashed the same board without trouble. So each probe's clock is recorded by
// its serial number, and nothing holds one clock for all of them (user
// 2026-12-12: 「stlink的默认频率根据各自的id缓存。不要统一记录」). Whoever
// needs a probe's clock looks it up here: OpenSN does, and the build and the
// board tests read the record of the PortTool they work beside.

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// DefaultKHz is the clock of a probe with no record: 4 MHz (an ST-Link V3
// gives 3.3 MHz), not ST's own 8 MHz default, at which board …0029 could not be
// erased at all (2026-12-07; reads at 8 MHz mostly worked, so the fault only
// showed when flashing).
const DefaultKHz = 4000

// SWDFreqChoices are the clocks a person may record, in kHz.
// 1000: board …002F could not erase two sectors in one go at 4 MHz, and could
// at 1 MHz (2026-12-09).
var SWDFreqChoices = []int{1000, 4000, 8000}

// RecordFile is where the probes' clocks are kept, as {"<serial>": kHz}. The
// panel sets it to stlink_swd.json in its data directory; the build and the
// board tests set it to that of the PortTool in Output/bin/<platform>/. ""
// keeps nothing: every probe runs at DefaultKHz.
var RecordFile string

var recordMu sync.Mutex

// ValidKHz says whether khz is one of SWDFreqChoices.
func ValidKHz(khz int) bool {
	for _, c := range SWDFreqChoices {
		if c == khz {
			return true
		}
	}
	return false
}

func readRecord() map[string]int {
	rec := map[string]int{}
	if RecordFile == "" {
		return rec
	}
	if b, err := os.ReadFile(RecordFile); err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	return rec
}

// KHzFor is the clock recorded for the probe sn, and whether there is a record.
// A probe with no record (or sn "") gets DefaultKHz.
func KHzFor(sn string) (khz int, recorded bool) {
	recordMu.Lock()
	defer recordMu.Unlock()
	if k, ok := readRecord()[sn]; ok && sn != "" && ValidKHz(k) {
		return k, true
	}
	return DefaultKHz, false
}

// SetKHz records the clock of the probe sn.
func SetKHz(sn string, khz int) error {
	if sn == "" {
		return fmt.Errorf("no ST-Link serial number to record the SWD clock under")
	}
	if !ValidKHz(khz) {
		return fmt.Errorf("SWD clock %d kHz is not one of %v", khz, SWDFreqChoices)
	}
	if RecordFile == "" {
		return fmt.Errorf("no file to record the SWD clock in")
	}
	recordMu.Lock()
	defer recordMu.Unlock()
	rec := readRecord()
	rec[sn] = khz
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(RecordFile, append(b, '\n'), 0o644)
}
