package ptpanel

import (
	"os"
	"testing"

	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

func TestGuardMismatch(t *testing.T) {
	cases := []struct {
		st, ctl string
		want    bool
	}{
		{"", "", false},
		{"AAA", "", false},    // control UID unknown: no verdict yet
		{"", "AAA", false},    // ST-Link UID unknown: no verdict yet
		{"AAA", "AAA", false}, // same board
		{"aaa", "AAA", false}, // case-insensitive, same board
		{"AAA", "BBB", true},  // different boards
	}
	for _, c := range cases {
		if got := guardMismatch(c.st, c.ctl); got != c.want {
			t.Fatalf("guardMismatch(%q,%q)=%v want %v", c.st, c.ctl, got, c.want)
		}
	}
}

func TestMatchControlPort(t *testing.T) {
	ports := map[string]string{"COM3": "BOARDA", "sim": "00FACADE00FACADE00FACADE", "COM5": ""}
	probe := func(p string) string { return ports[p] }
	cands := []string{"COM3", "sim", "COM5"}

	if got, ok := matchControlPort("00FACADE00FACADE00FACADE", cands, probe); !ok || got != "sim" {
		t.Fatalf("sim UID -> (%q,%v), want sim,true", got, ok)
	}
	if got, ok := matchControlPort("boarda", cands, probe); !ok || got != "COM3" {
		t.Fatalf("case-insensitive -> (%q,%v), want COM3,true", got, ok)
	}
	if _, ok := matchControlPort("NOSUCH", cands, probe); ok {
		t.Fatalf("unknown UID should not match")
	}
	if _, ok := matchControlPort("", cands, probe); ok {
		t.Fatalf("empty want should not match")
	}
}

func TestStlinkForUID(t *testing.T) {
	probes := []stlink.Probe{
		{SN: "P1", Target: "AAA"},
		{SN: "P2", Target: ""},
		{SN: "P3", Target: "BBB"},
	}
	if got := stlinkForUID("bbb", probes); got != "P3" {
		t.Fatalf("got %q, want P3", got)
	}
	if got := stlinkForUID("ccc", probes); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := stlinkForUID("", probes); got != "" {
		t.Fatalf("empty uid matched %q", got)
	}
}

func TestDecideSelect(t *testing.T) {
	const uid = "00FACADE00FACADE00FACADE"
	cases := []struct {
		name    string
		powered bool
		class   stlinkusb.FixtureClass
		port    string
		want    string // state
		reason  string
	}{
		{"not powered", false, stlinkusb.ClassUnpowered, "", "unpowered", ""},
		{"blank offers flash", true, stlinkusb.ClassBlank, "", "needflash", "blank"},
		{"foreign offers flash", true, stlinkusb.ClassOtherFirmware, "", "needflash", "other_firmware"},
		{"other version offers flash", true, stlinkusb.ClassOtherVersion, "", "needflash", "other_version"},
		{"an older fixture on RS232 is used (decision 225)", true, stlinkusb.ClassOtherVersion, "sim", "switched", ""},
		{"shipped but no control port yet", true, stlinkusb.ClassShipped, "", "shipped", ""},
		{"shipped with control port switches", true, stlinkusb.ClassShipped, "sim", "switched", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := decideSelect(c.powered, uid, c.class, c.port)
			if out.State != c.want {
				t.Fatalf("state=%q want %q", out.State, c.want)
			}
			if c.want == "needflash" && out.Reason != c.reason {
				t.Fatalf("reason=%q want %q", out.Reason, c.reason)
			}
			if c.want == "switched" && out.Port != c.port {
				t.Fatalf("port=%q want %q", out.Port, c.port)
			}
		})
	}
}

func TestFakeProbesOnlyOnTestInstance(t *testing.T) {
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=FAKE1,uid=00FACADE00FACADE00FACADE,volts=3.3,class=shipped")
	defer os.Unsetenv("PORTTOOL_FAKE_STLINK")

	isTestInstance = false
	if _, ok := fakeProbes(); ok {
		t.Fatalf("fake probes must be off outside a test instance")
	}
	isTestInstance = true
	defer func() { isTestInstance = false }()

	fps, ok := fakeProbes()
	if !ok || len(fps) != 1 || fps[0].SN != "FAKE1" || fps[0].UID != "00FACADE00FACADE00FACADE" {
		t.Fatalf("parse = %+v, ok=%v", fps, ok)
	}
	list, ok := fakeProbeList()
	if !ok || len(list) != 1 || !list[0].Powered {
		t.Fatalf("list = %+v, ok=%v", list, ok)
	}
}

func TestFakeProbesUnpoweredAndMulti(t *testing.T) {
	isTestInstance = true
	defer func() { isTestInstance = false }()
	os.Setenv("PORTTOOL_FAKE_STLINK", "sn=A,uid=AAA,volts=0.08;sn=B,uid=BBB,class=blank")
	defer os.Unsetenv("PORTTOOL_FAKE_STLINK")
	fps, ok := fakeProbes()
	if !ok || len(fps) != 2 {
		t.Fatalf("want 2 probes, got %+v", fps)
	}
	if fps[0].Volts > stlinkusb.PoweredVolts {
		t.Fatalf("probe A should be unpowered")
	}
	if fps[1].Class != stlinkusb.ClassBlank {
		t.Fatalf("probe B class = %q", fps[1].Class)
	}
}

func TestNeedflashKey(t *testing.T) {
	cases := map[string]string{
		"blank":          "go.stflow.flash_blank",
		"other_version":  "go.stflow.flash_other_version",
		"other_firmware": "go.stflow.flash_other_firmware",
	}
	for reason, key := range cases {
		if got := needflashKey(reason); got != key {
			t.Fatalf("needflashKey(%q)=%q want %q", reason, got, key)
		}
	}
}
