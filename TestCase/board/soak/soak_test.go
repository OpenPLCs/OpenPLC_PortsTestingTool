package main

import (
	"reflect"
	"testing"
)

// The report as fixture 0.18.10 printed it on 2026-11-25, with the line
// before it and the banner after a reset.
var realReport = []string{
	"OK rtc.read init=0 clk=lse date=00-01-02 time=18:49:00",
	"--- UsageFault ---",
	"frame @ 0x2407FF50 (MSP)  EXC_RETURN = 0xFFFFFFE9",
	"R0  = 0x00000001  R1 = 0x24000AF8  R2 = 0x00000000  R3 = 0x00000000",
	"R12 = 0x00000000  LR = 0x08008177  PC = 0x08008176  xPSR = 0x21000000",
	"CFSR = 0x01000000  HFSR = 0x00000000",
	"  UsageFault: UNALIGNED",
	"=== port tool 0.18.10 ===",
}

func TestFaultReportIsKeptAndDecoded(t *testing.T) {
	var kept []string
	for _, l := range realReport {
		if inFault(l, len(kept) > 0) {
			kept = append(kept, l)
		}
	}
	want := realReport[1:7]
	if !reflect.DeepEqual(kept, want) {
		t.Fatalf("kept lines:\n%q\nwant:\n%q", kept, want)
	}
	if got := reportAddrs(kept); !reflect.DeepEqual(got, []string{"0x08008177", "0x08008176"}) {
		t.Fatalf("addresses %v, want LR then PC", got)
	}
}

// The stuck-clock check (TODO #122): two rtc.read replies 1.5 s apart must
// differ, or the RTC shadow froze. These exercise the comparison logic without
// a board.
func TestRtcStamp(t *testing.T) {
	cases := []struct {
		line  string
		want  string
		found bool
	}{
		{"OK rtc.read init=1 clk=lse date=26-09-07 time=13:45:07", "26-09-07 13:45:07", true},
		{"OK rtc.read init=1 clk=lse time=00:00:01", "00:00:01", true},
		{"OK rtc.read init=0 clk=lse date=00-01-02", "", false},
		{"RTC_TEST: not up yet, running MX_RTC_Init()", "", false},
	}
	for _, c := range cases {
		got, ok := rtcStamp(c.line)
		if ok != c.found || got != c.want {
			t.Errorf("rtcStamp(%q) = %q,%v want %q,%v", c.line, got, ok, c.want, c.found)
		}
	}
}

func TestRtcMoved(t *testing.T) {
	const a = "OK rtc.read init=1 clk=lse date=26-09-07 time=13:45:07"
	const bMoved = "OK rtc.read init=1 clk=lse date=26-09-07 time=13:45:09"
	const dayRoll = "OK rtc.read init=1 clk=lse date=26-09-08 time=00:00:00"

	// A stuck clock: identical replies 1.5 s apart -> not moved, parsed.
	if moved, parsed := rtcMoved(a, a); moved || !parsed {
		t.Errorf("rtcMoved(stuck) = %v,%v want false,true", moved, parsed)
	}
	// A healthy clock: seconds advanced.
	if moved, parsed := rtcMoved(a, bMoved); !moved || !parsed {
		t.Errorf("rtcMoved(ticking) = %v,%v want true,true", moved, parsed)
	}
	// Same time but the date rolled over -> still counts as moving.
	if moved, parsed := rtcMoved(a, dayRoll); !moved || !parsed {
		t.Errorf("rtcMoved(day roll) = %v,%v want true,true", moved, parsed)
	}
	// Unparseable reply -> parsed=false, caller must not fail the board on it.
	if _, parsed := rtcMoved(a, "garbage"); parsed {
		t.Errorf("rtcMoved(garbage) parsed = true, want false")
	}
}

func TestExceptionNames(t *testing.T) {
	for v, want := range map[uint32]string{0: "none, thread mode", 3: "HardFault", 6: "UsageFault", 16: "IRQ 0"} {
		if got := excName(v); got != want {
			t.Errorf("excName(%d) = %q, want %q", v, got, want)
		}
	}
}
