package stlink_test

import (
	"path/filepath"
	"strings"
	"testing"

	"PortTool/src/stlink"
)

// Each probe runs at its own recorded clock; one with no record at the
// default; a run's override does not touch the record (decision 252).
func TestClockIsPerProbe(t *testing.T) {
	f := fake(t)
	saved := stlink.RecordFile
	stlink.RecordFile = filepath.Join(t.TempDir(), "stlink_swd.json")
	t.Cleanup(func() { stlink.RecordFile = saved })

	if k, rec := stlink.KHzFor("AAA"); rec || k != stlink.DefaultKHz {
		t.Fatalf("no record: %d %v, want the default", k, rec)
	}
	if err := stlink.SetKHz("AAA", 1000); err != nil {
		t.Fatal(err)
	}
	if err := stlink.SetKHz("BBB", 8000); err != nil {
		t.Fatal(err)
	}
	if err := stlink.SetKHz("CCC", 1234); err == nil {
		t.Error("a clock outside the choices was recorded")
	}
	if err := stlink.SetKHz("", 1000); err == nil {
		t.Error("a clock was recorded without a serial number")
	}

	freqOf := func(sn string, p stlink.Programmer) string {
		t.Helper()
		f.Calls = nil
		if _, err := p.Blank(); err != nil {
			t.Fatal(err)
		}
		for _, a := range strings.Fields(f.Calls[0]) {
			if strings.HasPrefix(a, "freq=") {
				return a
			}
		}
		t.Fatalf("%s: no freq= in %q", sn, f.Calls[0])
		return ""
	}
	for sn, want := range map[string]string{"AAA": "freq=1000", "BBB": "freq=8000", "ZZZ": "freq=4000"} {
		p, err := stlink.OpenSN(sn)
		if err != nil {
			t.Fatal(err)
		}
		if got := freqOf(sn, p); got != want {
			t.Errorf("%s ran at %s, want %s", sn, got, want)
		}
	}
	p, _ := stlink.OpenSN("AAA")
	if got := freqOf("AAA", p.WithKHz(8000)); got != "freq=8000" {
		t.Errorf("--freq for this run: %s", got)
	}
	if k, _ := stlink.KHzFor("AAA"); k != 1000 {
		t.Errorf("a run's override changed the record to %d", k)
	}
}
