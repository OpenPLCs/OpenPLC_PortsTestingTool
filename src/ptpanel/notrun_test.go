package ptpanel

// A full-test step passes when every ticked item ran and passed; ticked items
// that could not run (no wiring, no adapter, a port the board does not have)
// do not pass silently: the step says which and asks to untick them and run
// again (user 2026-12-14).

import (
	"strings"
	"testing"

	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
)

func TestTickedItemThatDidNotRunDoesNotPass(t *testing.T) {
	steps := []ptreport.StepResult{
		{ID: "eth.link", Outcome: ptreport.OutcomePass},
		{ID: "knx.ext", Outcome: ptreport.OutcomeSkipped, Reason: ptlib.ReasonNoKNXPeer + " none"}, // the engine adds the detail
		{ID: "temp.read", Outcome: ptreport.OutcomePass},
	}
	o, why := itemsOutcome(steps, false)
	if o != ptreport.OutcomeError {
		t.Fatalf("outcome %s, want ERROR: the ticked KNX exchange never ran", o)
	}
	if why != "knx.ext: "+ptlib.ReasonNoKNXPeer+": "+NotRunHint {
		t.Errorf("reason %q should name the item, its reason code and ask to untick it", why)
	}
}

func TestItemsOutcomeRules(t *testing.T) {
	pass := ptreport.StepResult{ID: "a", Outcome: ptreport.OutcomePass}
	for _, c := range []struct {
		name    string
		steps   []ptreport.StepResult
		stopped bool
		want    ptreport.Outcome
	}{
		{"all passed", []ptreport.StepResult{pass}, false, ptreport.OutcomePass},
		{"recorded only", []ptreport.StepResult{pass, {ID: "b", Outcome: ptlib.Recorded}}, false, ptreport.OutcomePass},
		{"not ticked", []ptreport.StepResult{pass, {ID: "b", Outcome: ptreport.OutcomeSkipped, Reason: ptlib.ReasonNotTicked}}, false, ptreport.OutcomePass},
		{"no reference board", []ptreport.StepResult{pass, {ID: "b", Outcome: ptreport.OutcomeSkipped, Reason: ptlib.ReasonNoRef}}, false, ptreport.OutcomeError},
		// The first failure is the reason; the items it left unrun are not another one.
		{"after a failure", []ptreport.StepResult{{ID: "a", Outcome: ptreport.OutcomeFail, Reason: "miss"},
			{ID: "b", Outcome: ptreport.OutcomeSkipped, Reason: ptlib.ReasonAfterFail}}, false, ptreport.OutcomeFail},
		{"stopped by the operator", []ptreport.StepResult{pass, {ID: "b", Outcome: ptreport.OutcomeSkipped, Reason: ptlib.ReasonStopped}}, true, ptreport.OutcomePass},
		{"stopped item while stopping", []ptreport.StepResult{{ID: "b", Outcome: ptreport.OutcomeStopped}}, true, ptreport.OutcomePass},
	} {
		if o, why := itemsOutcome(c.steps, c.stopped); o != c.want {
			t.Errorf("%s: %s %q, want %s", c.name, o, why, c.want)
		}
	}
	// A multi-channel item counts by its channels (decision 129).
	ch := ptreport.StepResult{ID: "din.level", Outcome: ptreport.OutcomePass,
		Channels: []ptreport.ChannelResult{{Ch: 1, Name: "DI1", Outcome: ptreport.OutcomePass}, {Ch: 2, Name: "DI2", Outcome: ptreport.OutcomeFail}}}
	if o, _ := itemsOutcome([]ptreport.StepResult{ch}, false); o != ptreport.OutcomeFail {
		t.Errorf("a failed channel gave %s", o)
	}
}

// The user-level step asks the demo's pt.caps: an item ticked in the
// configuration whose port the board does not report is named, not dropped.
func TestTickedItemOnAPortTheBoardLacks(t *testing.T) {
	caps := cfgGoldenCaps(t)
	var noCAN ptproto.Caps = caps
	noCAN.Ports = nil
	for _, p := range caps.Ports {
		if p.Name != "can" {
			noCAN.Ports = append(noCAN.Ports, p)
		}
	}
	on := true
	c := stageCfg{Items: map[string]itemCfg{"can.peer": {On: &on}}}
	if got := c.missingPorts(ptitems.Func, caps, false); len(got) != 0 {
		t.Errorf("every port reported, still missing %v", got)
	}
	got := c.missingPorts(ptitems.Func, noCAN, false)
	if strings.Join(got, ",") != "can.peer" {
		t.Errorf("missing %v, want can.peer", got)
	}
	// A port switched off in the configuration is not asked for.
	c.PortsOff = map[string]bool{"can": true}
	if got := c.missingPorts(ptitems.Func, noCAN, false); len(got) != 0 {
		t.Errorf("CAN switched off, still missing %v", got)
	}
}

// A step's reason names the item once, with the swept value when there is one,
// in the shape the big screen reads (line.js NOT_RUN).
func TestItemReasonNamesTheItemOnce(t *testing.T) {
	for _, c := range []struct{ id, sweep, reason, want string }{
		{"knx.ext", "", "knx.ext: knx_no_peer: " + NotRunHint, "knx.ext: knx_no_peer: " + NotRunHint},
		{"rs232.peer", "baud=9600", "rs232.peer: miss", "rs232.peer baud=9600: miss"},
		{"temp.read", "", "", "temp.read"},
		{"temp.read", "", "no board connected", "temp.read: no board connected"},
	} {
		if got := pickReason(ItemPick{Item: ptitems.Item{ID: c.id}, Sweep: c.sweep}, c.reason); got != c.want {
			t.Errorf("%s %s %q: %q, want %q", c.id, c.sweep, c.reason, got, c.want)
		}
	}
}
