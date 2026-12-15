package ptpanel

// The pass rule of a full-test step (user 2026-12-14): every ticked item ran
// and passed. What was tested is the report; nothing has to be ticked, but a
// ticked item that could not run (no wiring, no adapter, a port the board does
// not have) is named with its reason and the person is asked to untick it and
// run again, instead of the step passing without it.

import (
	"fmt"
	"strings"

	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
)

// NotRunHint ends the reason of a ticked item that did not run; the page
// shows it as line.reason.not_run.
const NotRunHint = "untick it and run again"

// ReasonNoPort: the board does not report the item's port (the demo lacks it).
const ReasonNoPort = "no_port"

// skipFine are the skip reasons that are not a ticked item left untested: not
// ticked, run on its calibration card, after the failure that is already the
// step's reason, or stopped by the operator.
var skipFine = map[string]bool{
	ptlib.ReasonNotTicked: true, ptlib.ReasonCalibration: true,
	ptlib.ReasonAfterFail: true, ptlib.ReasonStopped: true,
}

// itemsOutcome is the step's outcome from its items' results: the first item
// that failed, else the first ticked item that did not run, else pass.
// stopped says the operator stopped the run.
func itemsOutcome(steps []ptreport.StepResult, stopped bool) (ptreport.Outcome, string) {
	notRun := ""
	for _, st := range steps {
		o := st.Outcome
		// A multi-channel item has no result of its own: its channels count (decision 129).
		if len(st.Channels) > 0 {
			o = ptlib.Worst(st.Channels)
		}
		switch {
		case o == ptreport.OutcomePass, o == ptlib.Recorded:
		case o == ptreport.OutcomeSkipped:
			// The reason code is the first word; the engine may add a detail after it.
			code, _, _ := strings.Cut(st.Reason, " ")
			if !skipFine[code] && notRun == "" {
				notRun = fmt.Sprintf("%s: %s: %s", st.ID, code, NotRunHint)
			}
		case o == ptreport.OutcomeStopped && stopped:
		default:
			return o, fmt.Sprintf("%s: %s", st.ID, st.Reason)
		}
	}
	if notRun != "" && !stopped {
		return ptreport.OutcomeError, notRun
	}
	return ptreport.OutcomePass, ""
}

// missingPorts are the items the configuration ticks for st whose port caps
// does not report: picks drops them, the step names them (decision 127).
func (c stageCfg) missingPorts(st ptitems.Stage, caps ptproto.Caps, refUnused bool) []string {
	var out []string
	for _, it := range ptitems.Catalogue {
		if !it.In(st) || c.PortsOff[it.Port] || !c.inMethod(st, it, refUnused) || !c.on(st, it, refUnused) {
			continue
		}
		if _, ok := caps.Port(it.Port); !ok {
			out = append(out, it.ID)
		}
	}
	return out
}
