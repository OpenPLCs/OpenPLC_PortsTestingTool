package ptseq

// Rates the executor works out from what the board reported, added to the
// attempt like peer statistics: recorded, not judged (decision 151,
// PORTTOOL-FLOW.md B.9 「上下行分开测」 and C.3.6 in $PROD).

import (
	"strconv"
	"time"

	"PortTool/src/ptrate"
	"PortTool/src/ptcheck"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
)

// Field names of the derived rates.
const (
	RateDown    = "down_kbps"  // PC -> board, eth / usb mode=sink
	RateUp      = "up_kbps"    // board -> PC, eth / usb mode=source
	RateSDRAMWr = "write_mbps" // sdram.sweep
	RateSDRAMRd = "read_mbps"
)

// RateFields are the derived rates, in the order a card lists them.
var RateFields = []string{RateDown, RateUp, RateSDRAMWr, RateSDRAMRd}

// WithRates adds the rates this attempt worked out (RateFields) to what a
// check can read, so a plan judges a transfer rate like any other field
// (decision 255: eth / usb down_kbps and up_kbps, sdram write_mbps and
// read_mbps). The board's own fields win on a name clash; there is none today.
func WithRates(look ptcheck.Lookup, att *ptreport.Attempt) ptcheck.Lookup {
	return func(field string) (string, bool) {
		if v, ok := look(field); ok {
			return v, true
		}
		for _, k := range RateFields {
			if k == field {
				v, ok := att.Extra[k]
				return v, ok
			}
		}
		return "", false
	}
}

// setWindowRate records a session's transfer rate (down_kbps / up_kbps) from
// the board's own byte counts over a measured window: ptrate.WindowKbit drops
// the warm-up after the counter starts moving - DHCP, the PC's connect, TCP's
// slow start - and takes the rate over the next window. The same function
// measures T4-11 (ethload), so a plan step and T4-11 never read a different
// rate on the same link (decision 254). The rate is from the board's counts,
// not the PC's: what the PC wrote into its buffers is more than what arrived.
func setWindowRate(att *ptreport.Attempt, name string, samples []ptrate.Sample, warmup, window time.Duration) {
	if kbps, ok := ptrate.WindowKbit(samples, warmup, window); ok {
		att.SetExtra(name, strconv.FormatUint(kbps, 10))
	}
}

// setSweepRates is MB/s of the sweep's writes and reads: patterns x words x 4
// bytes over write_ms / verify_ms.
func setSweepRates(att *ptreport.Attempt, look ptcheck.Lookup) {
	u := func(k string) (uint64, bool) {
		v, ok := look(k)
		if !ok {
			return 0, false
		}
		n, err := strconv.ParseUint(v, 10, 64)
		return n, err == nil
	}
	pat, ok1 := u("patterns")
	words, ok2 := u("words_each")
	if !ok1 || !ok2 {
		return
	}
	bytes := pat * words * 4
	for _, x := range [][2]string{{RateSDRAMWr, "write_ms"}, {RateSDRAMRd, "verify_ms"}} {
		if ms, ok := u(x[1]); ok && ms > 0 {
			att.SetExtra(x[0], strconv.FormatFloat(ptrate.MB(bytes, float64(ms)), 'f', 1, 64))
		}
	}
}

func frameUint(f ptproto.Frame, k string) (uint64, bool) {
	v, ok := ptproto.Get(f.Fields, k)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	return n, err == nil
}
