// Package ptrate is the one place a transfer rate is worked out and the one
// place that says what unit each stored rate field holds (decision 253).
//
// The panel shows every transfer rate in bytes - KB/s, or MB/s when large,
// 1 KB = 1024 bytes - however it was measured (user 2026-12-12: 「全部统一」).
// What is stored stays as it was measured, so older reports and plans still
// read: the board's own kbps= and the reports' *_kbps fields are kbit/s, the
// SDRAM sweep's *_mbps are MB/s of 10^6 bytes, the SD card's *_bps bytes/s.
// The page converts each with FieldBytesPerSec and words it with one function.
//
// Not transfer rates, so not here: a serial line's baud (bps) is a setting,
// and the Ethernet link speed (speed, Mbit/s) is the PHY's negotiated line
// rate, which everyone states in Mbit/s.
package ptrate

// BytesPerSec is n bytes over ms milliseconds; 0 when no time passed.
func BytesPerSec(n uint64, ms float64) float64 {
	if ms <= 0 {
		return 0
	}
	return float64(n) * 1000 / ms
}

// Kbit is n bytes over ms milliseconds in kbit/s, whole, the unit of the
// board's kbps= and of the reports' *_kbps fields; 0 when no time passed.
func Kbit(n, ms uint64) uint64 {
	if ms == 0 {
		return 0
	}
	return n * 8 / ms
}

// MB is n bytes over ms milliseconds in MB/s of 10^6 bytes, the unit of the
// reports' write_mbps / read_mbps.
func MB(n uint64, ms float64) float64 { return BytesPerSec(n, ms) / 1e6 }

// Units of the stored rate fields, as bytes per second in one of them.
const (
	unitKbit    = 1000.0 / 8 // kbit/s
	unitMB      = 1e6        // MB/s of 10^6 bytes
	unitByteSec = 1.0        // bytes/s
)

// FieldBytesPerSec is, for every field that holds a transfer rate, how many
// bytes per second one unit of it is. The page reads it to show the field in
// KB/s or MB/s; a field not listed is not a rate.
var FieldBytesPerSec = map[string]float64{
	"kbps":       unitKbit, // the board's eth / usb frame: both directions added, last period
	"down_kbps":  unitKbit, // PC -> board (mode=sink), from the board's rx_bytes
	"up_kbps":    unitKbit, // board -> PC (mode=source), from the board's tx_bytes
	"peer_kbps":  unitKbit, // full-speed echo, what came back to the PC
	"write_mbps": unitMB,   // SDRAM sweep, writes
	"read_mbps":  unitMB,   // SDRAM sweep, reads
	"write_bps":  unitByteSec,
	"read_bps":   unitByteSec,
}
