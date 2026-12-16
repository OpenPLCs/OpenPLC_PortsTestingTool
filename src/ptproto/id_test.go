package ptproto

import "testing"

func TestParseID(t *testing.T) {
	for _, c := range []struct {
		line    string
		uid, fw string
		ok      bool
		knx     string
	}{
		{"OK uid=0039002F3432510339393938 porttool=0.18.9 rx_errors=0 rx_dropped=0", "0039002F3432510339393938", "0.18.9", true, ""},
		{"OK uid=003a00363432510339393938 porttool=0.18.12\r\n", "003A00363432510339393938", "0.18.12", true, ""},
		// residue before the reply on the same line (a look opened mid-stream)
		{"\x00garbOK uid=003400413135511439303538 porttool=0.18.19 rx_errors=0", "003400413135511439303538", "0.18.19", true, ""},
		{"OK uid=00340041 porttool=0.18.19", "", "", false, ""},                // not 24 digits
		{"OK uid=0039002F343251033939393Z porttool=0.18.9", "", "", false, ""}, // not hex
		{"OK uid=0039002F3432510339393938", "", "", false, ""},                 // no version
		{"OK rtc.read init=0", "", "", false, ""},
		{"uid=0039002F3432510339393938 porttool=0.18.9", "", "", false, ""}, // not a reply
		{"OK porttool=0.18.19 ports=18 lines=55", "", "", false, ""},        // pt.caps, not pt.id
		// a fixture built for the KNX TX circuit under test (KNX_TX_IDLE_HIGH=1) says so at the end
		{"OK uid=0039002F3432510339393938 porttool=0.19.3 rx_errors=0 rx_dropped=0 knx_tx=idle_high", "0039002F3432510339393938", "0.19.3", true, KNXTxIdleHigh},
		{"OK uid=0039002F3432510339393938 porttool=0.19.3 rx_errors=0 rx_dropped=0 knx_tx=idle_high\r\n", "0039002F3432510339393938", "0.19.3", true, "idle_high"},
	} {
		id, ok := ParseID(c.line)
		if ok != c.ok || id.UID != c.uid || id.Version != c.fw || id.KNXTx != c.knx {
			t.Errorf("ParseID(%q) = %+v %v, want %q %q %v knx_tx %q", c.line, id, ok, c.uid, c.fw, c.ok, c.knx)
		}
	}
	if id, ok := FindID([]string{"OK rtc.read init=0", "OK uid=0039002F3432510339393938 porttool=0.18.9"}); !ok || id.Version != "0.18.9" {
		t.Errorf("FindID: %+v %v", id, ok)
	}
}

func TestCapsVersion(t *testing.T) {
	if v, ok := CapsVersion("OK porttool=0.18.19 ports=18 lines=55 hold=1 led=1\r"); !ok || v != "0.18.19" {
		t.Errorf("header: %q %v", v, ok)
	}
	for _, l := range []string{"OK uid=0039002F3432510339393938 porttool=0.18.9", "ERR porttool=1", "porttool=0.18.19", "OK porttool="} {
		if v, ok := CapsVersion(l); ok {
			t.Errorf("CapsVersion(%q) = %q, want none", l, v)
		}
	}
}

func TestParseAge(t *testing.T) {
	a, err := ParseAge([]string{"OK rtc.read init=0", "OK age state=paused secs=3600 elapsed=612 rounds=3 fails=0 items=4 code=0"})
	if err != nil || a != (Age{State: "paused", Secs: 3600, Elapsed: 612, Rounds: 3, Items: 4}) {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := ParseAge([]string{"OK age state=run secs=60"}); err == nil {
		t.Error("a reply without elapsed= was taken")
	}
	if _, err := ParseAge([]string{"ERR age state=run"}); err == nil {
		t.Error("an ERR line was taken")
	}
}
