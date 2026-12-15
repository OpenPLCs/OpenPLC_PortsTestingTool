package ptpanel

// Step ① end to end on the simulated board (user 2026-12-14): the KNX exchange
// ticked without a KNX interface does not pass and says to untick it; unticked,
// the step runs, RS232 on every baud the board states and the network
// transfer by DHCP and then on the address DHCP gave, set as fixed, judged by
// the port spec table as shipped (the simulated board runs at line rate since
// its superloop stopped napping 15.6 ms during a transfer).

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"PortTool/src/ptitems"
	"PortTool/src/ptreport"
	"PortTool/src/ptstages"
)

func TestFunctionalStepOnTheSimulatedBoard(t *testing.T) {
	needSim(t)
	useTempStageCfg(t)
	plans, _ := filepath.Abs("../plans")
	PlanDir = plans
	t.Cleanup(func() { PlanDir = "" })

	s := New()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	defer s.Close()
	if st := call(t, srv, "/api/connect", map[string]any{"port": "sim"}); st["connected"] != true {
		t.Fatalf("connect: %v", st)
	}
	s.waitIPProbe() // the address the fixed run takes

	keep := map[string]bool{"rs232": true, "eth": true, "knx": true}
	off := map[string]bool{}
	for _, p := range ptitems.Ports {
		off[p.Port] = !keep[p.Port]
	}
	write := func(knx bool) {
		f := loadStageCfgs()
		f.RefUnused = true
		f.Func = stageCfg{Duration: "once", PortsOff: off, Items: map[string]itemCfg{"knx.ext": {On: &knx}}}
		if err := saveStageCfgs(f); err != nil {
			t.Fatal(err)
		}
	}

	write(true)
	r := s.Stages[ptstages.Functional](context.Background())
	if r.Outcome != ptreport.OutcomeError || r.Reason != "knx.ext: knx_no_peer: "+NotRunHint {
		for _, a := range r.Attempts {
			t.Logf("%s %s err=%q extra=%v", a.Extra["item"], a.Outcome, a.Err, a.Extra)
			for _, c := range a.Checks {
				if !c.Pass {
					t.Logf("   check %s=%q %+v", c.Check.Field, c.Got, c.Check)
				}
			}
		}
		t.Fatalf("KNX ticked, no interface: %s %q, want ERROR asking to untick knx.ext", r.Outcome, r.Reason)
	}

	write(false)
	r = s.Stages[ptstages.Functional](context.Background())
	if r.Outcome != ptreport.OutcomePass {
		t.Fatalf("KNX unticked: %s %q", r.Outcome, r.Reason)
	}
	var sent []string
	for _, a := range r.Attempts {
		sent = append(sent, a.Sent...)
	}
	all := strings.Join(sent, "\n")
	for _, b := range []string{"9600", "19200", "38400", "57600", "115200", "230400"} {
		if !strings.Contains(all, "pt.start rs232 baud="+b) {
			t.Errorf("RS232 was not run at %s", b)
		}
	}
	s.mu.Lock()
	addr := s.ip.addr
	s.mu.Unlock()
	if !strings.Contains(all, "ip=dhcp") || addr == "" || !strings.Contains(all, "ip="+addr) {
		t.Errorf("network transfer: want ip=dhcp then ip=%s; sent:\n%s", addr, all)
	}
	if os.Getenv("FUNCSIM_SHOW") != "" {
		t.Log(all)
	}
}
