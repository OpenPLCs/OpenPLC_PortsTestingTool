package ptpanel

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"PortTool/src/calstore"
	"PortTool/src/ptcheck"
	"PortTool/src/ptitems"
	"PortTool/src/ptplan"
	"PortTool/src/ptproto"
	"PortTool/src/ptseq"
	"PortTool/src/ptspec"
)

// The aging task the board runs by itself: one line per item,
// "<code> <target> <args>|<field>:<op>:<value>[:<max>];...", "-" for an item
// run but never judged; the limits taken from the criteria plan or the port
// spec table (PORTTOOL-FLOW.md C.3.9, decision 255).

// agingSpec is each aging item: its LED3 code (decision 189), the criteria
// plan step its checks come from, else its own checks as field=spec-key pairs
// from the port spec table, or "-" for none. AO -> AI (code 6) is
// agingAnalog's: its limits come from the board's calibration.
var agingSpec = []struct {
	Port   string
	Code   int
	Step   string
	Target string
	Args   string
	Specs  []string
}{
	{"temp", 1, "temperature", "temp.read", "ch=1,2", nil},
	{"sd", 2, "sd-integrity", "", "", nil},
	{"sdram", 3, "", "bg.sdram", "", []string{"ready=sdram.aging.ready", "mismatches=sdram.aging.mismatches"}},
	{"rtc", 4, "", "lse.freq", "", nil},                             // rtcChecks: the table and the card's ppm_max
	{"dout", 5, "", "bg.dodi", "", []string{"ok=dout.aging.ok"}}, // args: relay_ms, built in agingTask
	{"rs232", 7, "", "bg.rs232", "", []string{"ok=rs232.aging.ok"}},
	// RS485, CAN and KNX only transmit; step ⑤ judges them (decision 201).
	{"rs485", 8, "", "bg.rs485", "", []string{"-"}},
	{"can", 9, "", "bg.can", "", []string{"-"}},
	{"eth", 10, "", "bg.eth", "", []string{"ok=eth.aging.ok"}},
	{"knx", 11, "", "bg.knx", "", []string{"-"}},
	// Runs only with 「USB 陪跑」, which ticks it (decision 202).
	{"usb", 12, "", "bg.usb", "", []string{"ok=usb.aging.ok"}},
}

// specChecks are field=key pairs in the board's form, each comparison from
// the port spec table; "-" stays "-" (run, never judged).
func specChecks(pairs []string) (string, error) {
	if len(pairs) == 1 && pairs[0] == "-" {
		return "-", nil
	}
	var out []string
	for _, p := range pairs {
		field, key, ok := strings.Cut(p, "=")
		s, found := ptspec.Get(key)
		if !ok || !found {
			return "", fmt.Errorf("aging check %q names no spec in the table", p)
		}
		c, err := agingCheck(s.Check(field))
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	return strings.Join(out, ";"), nil
}

// agingDefaultOff are the aging items needing a resistor, a switch, a bus or a
// PC beyond the harness: unticked until switched on (false in ports_off).
var agingDefaultOff = map[string]bool{"rs485": true, "can": true, "eth": true, "knx": true, "usb": true}

// agingRetired are ports_off keys of aging items that no longer exist; a saved
// configuration drops them.
var agingRetired = []string{"rs485_pair", "can_pair", "eth_phy", "eth_rj45", "knx_bus"}

// agingOff says an aging item is not run: switched off, or default-off and never switched on (false in ports_off).
func agingOff(off map[string]bool, key string) bool {
	if v, set := off[key]; set {
		return v
	}
	return agingDefaultOff[key]
}

// ageCmdMax is the longest "pt.age add <line>" the board takes: its line
// limit less the NUL.
const ageCmdMax = ptproto.CommandLineMax - 1

// ageLineFits says the board takes the line whole; a longer one it drops.
func ageLineFits(line string) bool { return len("pt.age add ")+len(line) <= ageCmdMax }

// rtcChecks are the crystal's: running, and |ppm| within the R&D card's
// ppm_max when one is set (decision 190 「老化里的 RTC」, decision 164).
func rtcChecks(ppmMax string) []string {
	if x, err := strconv.ParseFloat(strings.TrimSpace(ppmMax), 64); err == nil && x >= 0 {
		f := strconv.FormatFloat(x, 'f', -1, 64)
		return []string{rtcReady(), "ppm:range:-" + f + ":" + f}
	}
	return []string{rtcReady(), "ppm:range:-1000000:1000000"} // no limit: only that a deviation was measured
}

// rtcReady is the crystal-running check, from the port spec table.
func rtcReady() string {
	c, err := specChecks([]string{"ready=rtc.aging.ready"})
	if err != nil {
		panic(err) // a key this file names; TestEverySpecIsUsed and the aging tests keep it there
	}
	return c
}

// agingTempFields are temp.read's temperatures, in 0.1 °C.
var agingTempFields = map[string]bool{"ch1[1]": true, "ch2[1]": true}

// agingTask builds the task lines for the aging configuration's ticked items
// but AO -> AI; ppmMax is the R&D card's rtc.lsefreq limit. The template's
// temperature limit replaces the plan's upper bound (decision 193).
func agingTask(plan *ptplan.Plan, c stageCfg, ppmMax string) ([]string, error) {
	steps := map[string]ptplan.Step{}
	for _, st := range plan.Steps {
		steps[st.ID] = st
	}
	var lines []string
	for _, a := range agingSpec {
		if agingOff(c.PortsOff, a.Port) {
			continue
		}
		var line string
		if a.Step == "" {
			checks, err := specChecks(a.Specs)
			if err != nil {
				return nil, fmt.Errorf("aging item %s: %w", a.Port, err)
			}
			args := a.Args
			switch a.Port {
			case "rtc":
				checks = strings.Join(rtcChecks(ppmMax), ";")
			case "dout":
				args = fmt.Sprintf("relay_ms=%d", c.agingRelay()*1000)
			}
			line = fmt.Sprintf("%d %s %s|%s", a.Code, a.Target, args, checks)
		} else {
			st, ok := steps[a.Step]
			if !ok {
				return nil, fmt.Errorf("criteria plan %q has no step %q for aging item %s", plan.Name, a.Step, a.Port)
			}
			target, args := a.Target, a.Args
			if target == "" {
				target, args = st.Target, strings.Join(st.ParamArgs(), " ")
			}
			var checks []string
			for _, ck := range st.Checks {
				// A rate this program works out from two frames (ptseq.RateFields)
				// is not something the board reports, and aging runs without this
				// program: the board judges only its own fields.
				if slices.Contains(ptseq.RateFields, ck.Field) {
					continue
				}
				if a.Port == "temp" && agingTempFields[ck.Field] && ck.Op == ptcheck.OpRange {
					mx := float64(c.agingTemp() * 10)
					ck.Max = &mx
				}
				s, err := agingCheck(ck)
				if err != nil {
					return nil, fmt.Errorf("aging item %s: %w", a.Port, err)
				}
				checks = append(checks, s)
			}
			if len(checks) == 0 {
				return nil, fmt.Errorf("aging item %s: step %q has no checks", a.Port, a.Step)
			}
			line = fmt.Sprintf("%d %s %s|%s", a.Code, target, args, strings.Join(checks, ";"))
		}
		if !ageLineFits(line) {
			return nil, fmt.Errorf("aging item %s: task line longer than the board takes", a.Port)
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("no aging item is ticked")
	}
	return lines, nil
}

func num(f *float64) string { return strconv.FormatFloat(*f, 'f', -1, 64) }

// agingCheck is one check in the board's form; only what the firmware judges.
func agingCheck(c ptcheck.Check) (string, error) {
	if strings.ContainsAny(c.Field+c.Value, ":;|") {
		return "", fmt.Errorf("check %s: value has a separator in it", c.Field)
	}
	switch c.Op {
	case ptcheck.OpEq, ptcheck.OpContains:
		return fmt.Sprintf("%s:%s:%s", c.Field, c.Op, c.Value), nil
	case ptcheck.OpRange:
		if c.Min == nil || c.Max == nil {
			return "", fmt.Errorf("check %s: the board judges a range only with both ends", c.Field)
		}
		return fmt.Sprintf("%s:range:%s:%s", c.Field, num(c.Min), num(c.Max)), nil
	}
	return "", fmt.Errorf("check %s: the board cannot judge op %q", c.Field, c.Op)
}

// cardPpmMax is the R&D card's ppm_max for rtc.lsefreq: the page memo's value,
// else the catalogue default.
func cardPpmMax() string {
	if v, ok := loadPageMemo()["rd"]["par|rtc.lsefreq|"+ptitems.ParamPpmMax]; ok {
		return v
	}
	for _, it := range ptitems.Catalogue {
		if it.ID == "rtc.lsefreq" {
			return it.Limits[ptitems.ParamPpmMax]
		}
	}
	return ""
}

// agingTolPct is the AO -> AI tolerance, % of full scale, from the port spec
// table (aout.aging.tol_pct): the two channels' calibration errors added, not
// measured (PORTTOOL-FLOW.md C.3.9).
func agingTolPct() float64 {
	v, err := strconv.ParseFloat(ptspec.Limit("aout.aging.tol_pct"), 64)
	if err != nil {
		panic(err)
	}
	return v
}

// agingAnalog is the AO -> AI task line: per channel the 25 % and 75 % points
// of the range both pairs share, as DAC millivolts to set (lo1 hi1 lo2 hi2),
// and for each point the window the round's lowest and highest raw AI count
// must stay in, from the board's k, b and the range formulas (C.3.9).
func agingAnalog(cal map[string]kb, ranges calstore.Ranges) (string, error) {
	var args, checks []string
	for ch := 1; ch <= 2; ch++ {
		ao, ai := fmt.Sprintf("AO%d", ch), fmt.Sprintf("AI%d", ch)
		ra, ri := ranges[ao], ranges[ai]
		kbo, oko := cal[ao]
		kbi, oki := cal[ai]
		if !oko || !oki || kbo.K == 0 || kbi.K == 0 {
			return "", fmt.Errorf("no calibration on the board for %s or %s", ao, ai)
		}
		if ra.Current() != ri.Current() {
			return "", fmt.Errorf("%s and %s are on different kinds of range; the harness needs both voltage or both current", ao, ai)
		}
		alo, afs := ra.Scale()
		ilo, ifs := ri.Scale()
		lo, fs := math.Max(math.Max(alo, ilo), ra.Min()), math.Min(afs, ifs)
		perRaw := ri.AINominal(1) // AI nominal per raw count
		tol := agingTolPct() / 100 * (fs - lo)
		raw := func(x float64) int { return int(math.Round((x - kbi.B) / kbi.K / perRaw)) }
		for _, p := range []struct {
			name string
			f    float64
		}{{"lo", 0.25}, {"hi", 0.75}} {
			v := lo + p.f*(fs-lo)
			mv := int(math.Max(0, math.Round(ra.AODACmV((v-kbo.B)/kbo.K))))
			args = append(args, fmt.Sprintf("%s%d=%d", p.name, ch, mv))
			f := fmt.Sprintf("raw%d%s", ch, p.name)
			a, b := raw(v-tol), raw(v+tol)
			checks = append(checks, fmt.Sprintf("%s_min:range:%d:%d;%s_max:range:%d:%d", f, a, b, f, a, b))
		}
	}
	return fmt.Sprintf("6 bg.aoai %s|%s", strings.Join(args, " "), strings.Join(checks, ";")), nil
}
