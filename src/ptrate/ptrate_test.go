package ptrate

import "testing"

func TestRates(t *testing.T) {
	if got := Kbit(62500, 500); got != 1000 { // 62500 bytes in 0.5 s = 1000 kbit/s
		t.Errorf("Kbit = %d", got)
	}
	if Kbit(1, 0) != 0 || BytesPerSec(1, 0) != 0 {
		t.Error("no time passed must give 0, not a division by zero")
	}
	if got := BytesPerSec(2048, 2000); got != 1024 {
		t.Errorf("BytesPerSec = %v", got)
	}
	if got := MB(3_000_000, 1000); got != 3 {
		t.Errorf("MB = %v", got)
	}
}

// Each stored unit, converted to bytes per second, is the same rate.
func TestFieldUnitsAgree(t *testing.T) {
	const bytes, ms = 1_000_000, 4000 // 250000 bytes/s
	want := BytesPerSec(bytes, ms)
	for field, got := range map[string]float64{
		"down_kbps":  float64(Kbit(bytes, ms)) * FieldBytesPerSec["down_kbps"],
		"write_mbps": MB(bytes, ms) * FieldBytesPerSec["write_mbps"],
		"read_bps":   want * FieldBytesPerSec["read_bps"],
	} {
		if got != want {
			t.Errorf("%s: %v bytes/s, want %v", field, got, want)
		}
	}
	for _, f := range []string{"bps", "speed"} {
		if _, ok := FieldBytesPerSec[f]; ok {
			t.Errorf("%s is a setting / line rate, not a transfer rate", f)
		}
	}
}
