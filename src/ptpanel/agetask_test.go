package ptpanel

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"PortTool/src/calstore"
	"PortTool/src/ptcheck"
	"PortTool/src/ptitems"
	"PortTool/src/ptplan"
	"PortTool/src/ptproto"
)

func TestAgingTaskFromTheShippedPlan(t *testing.T) {
	plan, err := ptplan.Load("../plans/station6-poweron.json")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := agingTask(&plan, stageCfg{}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1 temp.read ch=1,2|", "2 sd.integrity bytes=1048576|", "3 bg.sdram |ready:eq:1;mismatches:eq:0", "4 lse.freq |",
		"5 bg.dodi relay_ms=10000|ok:eq:1", "7 bg.rs232 |ok:eq:1"}
	if len(lines) != len(want) {
		t.Fatalf("%d lines, want %d: %q", len(lines), len(want), lines)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w) {
			t.Errorf("line %d = %q, want it to start %q", i, lines[i], w)
		}
	}
	// The plan's own limits ride along unchanged.
	if !strings.Contains(lines[0], "ch1[1]:range:0:600") {
		t.Errorf("limits not carried over: %q", lines)
	}
	if !strings.HasSuffix(lines[3], "|ready:eq:1;ppm:range:-1000000:1000000") {
		t.Errorf("rtc without a card limit: %q", lines[3])
	}
	set, _ := agingTask(&plan, stageCfg{}, "50")
	if !strings.HasSuffix(set[3], "|ready:eq:1;ppm:range:-50:50") {
		t.Errorf("rtc with ppm_max 50: %q", set[3])
	}
	off, _ := agingTask(&plan, stageCfg{PortsOff: map[string]bool{"sd": true, "rtc": true}}, "")
	if len(off) != 4 {
		t.Errorf("with sd and rtc off: %q", off)
	}
	// Items needing more than the harness run only once switched on (false in
	// ports_off); RS485, CAN and KNX are not judged (decision 201).
	relay := 25
	on, _ := agingTask(&plan, stageCfg{RelayS: &relay,
		PortsOff: map[string]bool{"rs485": false, "can": false, "eth": false, "knx": false, "usb": false}}, "")
	for _, w := range []string{"5 bg.dodi relay_ms=25000|ok:eq:1", "8 bg.rs485 |-", "9 bg.can |-",
		"10 bg.eth |ok:eq:1", "11 bg.knx |-", "12 bg.usb |ok:eq:1"} {
		if !strings.Contains(strings.Join(on, " | "), w) {
			t.Errorf("switched on, no line %q in %q", w, on)
		}
	}
	for _, l := range on {
		if !ageLineFits(l) {
			t.Errorf("line too long for the board: %q", l)
		}
	}
}

// A configuration saved before the aging items changed loads without the
// retired ones, with the default relay interval.
func TestAgingRetiredKeysDropped(t *testing.T) {
	c := stageCfg{Duration: "4", PortsOff: map[string]bool{"eth_rj45": false, "knx_bus": false, "sd": true}}
	c.fillAging(ptitems.Aging)
	if len(c.PortsOff) != 1 || !c.PortsOff["sd"] || c.agingRelay() != agingRelayDefault {
		t.Errorf("after fill: %+v relay %d", c.PortsOff, c.agingRelay())
	}
	if c.check(ptitems.Aging, ptproto.Caps{}, false) != nil {
		t.Errorf("filled configuration refused")
	}
	for _, r := range []int{0, agingRelayMax + 1} {
		bad := c
		bad.RelayS = &r
		if bad.check(ptitems.Aging, ptproto.Caps{}, false) == nil {
			t.Errorf("relay interval %d accepted", r)
		}
	}
}

func TestAgingCheckRefusesWhatTheBoardCannotJudge(t *testing.T) {
	one := 1.0
	for _, c := range []ptcheck.Check{
		{Field: "x", Op: ptcheck.OpNe, Value: "1"},
		{Field: "x", Op: ptcheck.OpRange, Min: &one},
		{Field: "x", Op: ptcheck.OpEq, Value: "a;b"},
	} {
		if _, err := agingCheck(c); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
}

func TestAgingAnalogPoints(t *testing.T) {
	one := map[string]kb{"AI1": {1, 0}, "AI2": {1, 0}, "AO1": {1, 0}, "AO2": {1, 0}}
	rs := calstore.Ranges{"AI1": calstore.RangeVoltage, "AO1": calstore.RangeVoltage,
		"AI2": calstore.RangeCurrent, "AO2": calstore.RangeAO020}
	line, err := agingAnalog(one, rs)
	if err != nil {
		t.Fatalf("%q %v", line, err)
	}
	t.Logf("%d characters: %s", len(line), line)
	// AO1 voltage: 25 % of 0-10 V is 2500 mV at the DAC; AI1 reads it back
	// through the divider, raw = 2500 / AINominal(1).
	lo, fs := calstore.RangeVoltage.Scale()
	v := lo + 0.25*(fs-lo)
	want := math.Round(v / calstore.RangeVoltage.AINominal(1))
	var lo1, hi1, lo2, hi2, a, b, a2, b2 int
	if _, err := fmt.Sscanf(line, "6 bg.aoai lo1=%d hi1=%d lo2=%d hi2=%d|raw1lo_min:range:%d:%d;raw1lo_max:range:%d:%d;",
		&lo1, &hi1, &lo2, &hi2, &a, &b, &a2, &b2); err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	if lo1 != int(math.Round(v)) || hi1 != int(math.Round(lo+0.75*(fs-lo))) || float64(a) >= want || float64(b) <= want || a != a2 || b != b2 {
		t.Errorf("AO1/AI1 low point: lo1=%d hi1=%d raw %d..%d, want lo1=%v around raw %v", lo1, hi1, a, b, v, want)
	}
	for _, f := range []string{"raw1lo", "raw1hi", "raw2lo", "raw2hi"} {
		if !strings.Contains(line, f+"_min:range:") || !strings.Contains(line, f+"_max:range:") {
			t.Errorf("no window for %s: %q", f, line)
		}
	}
	if _, err := agingAnalog(one, calstore.Ranges{"AI1": calstore.RangeCurrent, "AO1": calstore.RangeVoltage,
		"AI2": calstore.RangeCurrent, "AO2": calstore.RangeAO020}); err == nil {
		t.Error("voltage AO into a current AI accepted")
	}
	if _, err := agingAnalog(map[string]kb{}, rs); err == nil {
		t.Error("no calibration accepted")
	}
}

// Aging's temperature limit (decision 193): 60 °C when nothing is set, the
// template's value as the upper bound of both channels in the pt.age add line,
// the plan's lower bound and other checks kept; bad values are refused.
func TestAgingTemperatureLimit(t *testing.T) {
	path := useTempStageCfg(t)
	plans, _ := filepath.Abs("../plans")
	PlanDir = plans
	t.Cleanup(func() { PlanDir = "" })

	if got := loadStageCfgs().Aging.agingTemp(); got != 60 {
		t.Errorf("no file: limit %d, want 60", got)
	}
	if err := os.WriteFile(path, []byte(`{"aging":{"duration":"4"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := loadStageCfgs(); f.Aging.agingTemp() != 60 || f.Func.TempMax != nil {
		t.Errorf("older file: aging %d, func %v; want 60 and none", f.Aging.agingTemp(), f.Func.TempMax)
	}

	s := New()
	for _, c := range []struct {
		stage string
		temp  int
		ok    bool
	}{{"aging", 45, true}, {"aging", 100, true}, {"aging", 0, false}, {"aging", 101, false},
		{"aging", -5, false}, {"func", 50, false}} {
		tm := c.temp
		out := postCfg(t, s.Handler(), map[string]any{"stage": c.stage, "cfg": stageCfg{Duration: cfgStages[ptitems.Stage(c.stage)], TempMax: &tm}})
		if (out["error"] == nil) != c.ok {
			t.Errorf("%s temp_max %d: error %v, want accepted=%v", c.stage, c.temp, out["error"], c.ok)
		}
	}
	tm := 45
	if out := postCfg(t, s.Handler(), map[string]any{"stage": "aging", "cfg": stageCfg{Duration: "4", TempMax: &tm}}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	x := &lineStation{srv: s}
	x.tile.Sim = true // no AO -> AI line, which would read the board's calibration
	lines, err := x.agingLines()
	if err != nil {
		t.Fatal(err)
	}
	add := prefixed("pt.age add ", lines)[0]
	if !strings.HasPrefix(add, "pt.age add 1 temp.read ch=1,2|") ||
		!strings.Contains(add, "ch1[1]:range:0:450") || !strings.Contains(add, "ch2[1]:range:0:450") ||
		!strings.Contains(add, "ok:eq:1") || !strings.Contains(add, "vdda:range:") {
		t.Errorf("temp line with a 45 °C limit: %q", add)
	}
}
