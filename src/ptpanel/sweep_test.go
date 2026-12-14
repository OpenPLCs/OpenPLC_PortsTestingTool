package ptpanel

// The user-level test runs every value of a swept required input: each baud
// the board states on RS232, RS485 and CAN, and the network address by DHCP
// then fixed (user 2026-12-14). The fixture's own steps (functional, aging)
// keep their one value.

import (
	"context"
	"strings"
	"testing"
	"time"

	"PortTool/src/ptitems"
	"PortTool/src/ptreport"
)

func catPick(t *testing.T, id string, peer ptitems.Peer, params map[string]string) ItemPick {
	t.Helper()
	it, ok := catalogueItem(id)
	if !ok {
		t.Fatalf("%s is not in the catalogue", id)
	}
	return ItemPick{Item: it, Peer: peer, Params: params}
}

func sweepSummary(picks []ItemPick) string {
	var out []string
	for _, p := range picks {
		s := p.Item.ID
		if p.Sweep != "" {
			s += "[" + p.Sweep + "]"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestUserLevelSweepsEveryBaudTheBoardStates(t *testing.T) {
	caps := cfgGoldenCaps(t)
	picks := []ItemPick{
		catPick(t, "rs232.peer", ptitems.PeerPC, map[string]string{"baud": "115200", "period": "500"}),
		catPick(t, "temp.read", ptitems.PeerNone, nil),
	}
	got := sweepPicks(ptitems.User, picks, caps, 0)
	want := "rs232.peer[baud=9600] rs232.peer[baud=19200] rs232.peer[baud=38400] rs232.peer[baud=57600] " +
		"rs232.peer[baud=115200] rs232.peer[baud=230400] temp.read"
	if s := sweepSummary(got); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
	for _, p := range got[:6] {
		if p.Params["baud"] != strings.TrimPrefix(p.Sweep, "baud=") || p.Params["period"] != "500" {
			t.Errorf("%s runs with %v: the swept value replaces the configured one, the rest stay", p.Sweep, p.Params)
		}
	}
	// Each run has its own parameters: changing one does not change another.
	got[0].Params["period"] = "1"
	if got[1].Params["period"] != "500" || picks[0].Params["baud"] != "115200" {
		t.Error("the swept picks share one parameter map")
	}
}

func TestFixtureStepsDoNotSweep(t *testing.T) {
	caps := cfgGoldenCaps(t)
	for _, st := range []ptitems.Stage{ptitems.Func, ptitems.Aging, ptitems.RD} {
		picks := []ItemPick{catPick(t, "rs485.peer", ptitems.PeerPC, map[string]string{"baud": "115200"})}
		if s := sweepSummary(sweepPicks(st, picks, caps, 0)); s != "rs485.peer" {
			t.Errorf("%s: %s, want the configured run only", st, s)
		}
	}
}

// With a duration the configured pick still runs in the timed part; the sweep
// runs before it, one value at a time.
func TestTimedUserLevelKeepsTheConfiguredRun(t *testing.T) {
	picks := []ItemPick{catPick(t, "rs485.peer", ptitems.PeerPC, map[string]string{"baud": "115200"})}
	got := sweepPicks(ptitems.User, picks, cfgGoldenCaps(t), 30*time.Minute)
	want := "rs485.peer[baud=9600] rs485.peer[baud=19200] rs485.peer[baud=38400] rs485.peer[baud=57600] " +
		"rs485.peer[baud=115200] rs485.peer"
	if s := sweepSummary(got); s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
}

// Against the reference board CAN's two ends must run one rate (decision 135):
// in a sweep the reference board follows the board under test.
func TestCANSweepTakesTheReferenceBoardAlong(t *testing.T) {
	caps := cfgGoldenCaps(t)
	ref := sweepPicks(ptitems.User, []ItemPick{catPick(t, "can.peer", ptitems.PeerRef, nil)}, caps, 0)
	if len(ref) != 4 {
		t.Fatalf("CAN swept %d values, want 4", len(ref))
	}
	for _, p := range ref {
		if p.RefParams["baud"] != p.Params["baud"] || p.Params["baud"] == "" {
			t.Errorf("%s: board %q, reference board %q", p.Sweep, p.Params["baud"], p.RefParams["baud"])
		}
	}
	for _, p := range sweepPicks(ptitems.User, []ItemPick{catPick(t, "can.peer", ptitems.PeerPC, nil)}, caps, 0) {
		if p.RefParams != nil {
			t.Errorf("%s against this PC's CANable sets the reference board: %v", p.Sweep, p.RefParams)
		}
	}
}

func TestEthSweepIsDHCPThenFixed(t *testing.T) {
	got := sweepPicks(ptitems.User, []ItemPick{catPick(t, "eth.xfer", ptitems.PeerPC, map[string]string{"ip": "dhcp"})}, cfgGoldenCaps(t), 0)
	if s := sweepSummary(got); s != "eth.xfer[ip=dhcp] eth.xfer[ip="+ptitems.StaticIP+"]" {
		t.Fatalf("got %s", s)
	}
}

// The fixed address is the one the board was given by DHCP just before: it is
// on this PC's network, and no address is written into PortTool.
func TestFixedAddressIsTheOneDHCPGave(t *testing.T) {
	s := New()
	var sent []string
	run := s.sweepRunner(func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		sent = append(sent, picks[0].Params["ip"])
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	})
	static := catPick(t, "eth.xfer", ptitems.PeerPC, map[string]string{"ip": ptitems.StaticIP})
	static.Sweep = "ip=" + ptitems.StaticIP

	r := run(context.Background(), []ItemPick{static}, false)
	if r.Outcome != ptreport.OutcomeError || len(sent) != 0 {
		t.Errorf("no address known: %s %q, sent %v; want an error before the board is touched", r.Outcome, r.Reason, sent)
	}

	s.mu.Lock()
	s.ip.addr = "192.168.1.50"
	s.mu.Unlock()
	if r := run(context.Background(), []ItemPick{static}, false); r.Outcome != ptreport.OutcomePass || strings.Join(sent, ",") != "192.168.1.50" {
		t.Errorf("got %s, sent %v", r.Outcome, sent)
	}
	if static.Params["ip"] != ptitems.StaticIP {
		t.Error("resolving the address changed the configured pick")
	}
	// Other picks pass through untouched.
	other := catPick(t, "eth.xfer", ptitems.PeerPC, map[string]string{"ip": "dhcp"})
	sent = nil
	run(context.Background(), []ItemPick{other}, false)
	if strings.Join(sent, ",") != "dhcp" {
		t.Errorf("a DHCP pick ran with %v", sent)
	}
}

// Swept runs go one by one even in a timed step, and a failure names the value.
func TestSweptRunsGoOneByOneAndAFailureNamesTheValue(t *testing.T) {
	caps := cfgGoldenCaps(t)
	picks := sweepPicks(ptitems.User, []ItemPick{catPick(t, "rs232.peer", ptitems.PeerPC, nil)}, caps, 0)
	var ran []string
	run := func(ctx context.Context, ps []ItemPick, timed bool) ptreport.StepResult {
		if timed || len(ps) != 1 {
			t.Fatalf("a swept run went timed=%v with %d picks", timed, len(ps))
		}
		ran = append(ran, ps[0].Params["baud"])
		if ps[0].Params["baud"] == "38400" {
			return ptreport.StepResult{Outcome: ptreport.OutcomeFail, Reason: "miss=3"}
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	r := runConfig(context.Background(), run, picks, time.Hour)
	if r.Outcome != ptreport.OutcomeFail || strings.Join(ran, ",") != "9600,19200,38400" {
		t.Fatalf("outcome %s ran %v", r.Outcome, ran)
	}
	if !strings.Contains(r.Reason, "rs232.peer") || !strings.Contains(r.Reason, "baud=38400") || !strings.Contains(r.Reason, "miss=3") {
		t.Errorf("reason %q does not say which value failed", r.Reason)
	}
}
