package ptpanel

// Step ① end to end on the simulated board (user 2026-12-14): the KNX exchange
// ticked without a KNX interface does not pass and says to untick it; unticked,
// the step runs, RS232 on every baud the board states and the network
// transfer by DHCP and then on the address DHCP gave, set as fixed.

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"PortTool/src/ptitems"
	"PortTool/src/ptreport"
	"PortTool/src/ptspec"
	"PortTool/src/ptstages"
)

func TestFunctionalStepOnTheSimulatedBoard(t *testing.T) {
	needSim(t)
	useTempStageCfg(t)
	plans, _ := filepath.Abs("../plans")
	PlanDir = plans
	t.Cleanup(func() { PlanDir = "" })

	// The simulated board's network runs at a few Mbit/s, not a real board's
	// 100: the rate limits are lowered here, the run is what is tested.
	slow := regexp.MustCompile(`("key": "eth\.(down|up|mirror)\.rate_min",[^}]*"min": )\d+`).
		ReplaceAll(ptspec.Initial(), []byte("${1}1"))
	useSpecs := func(b []byte) {
		p := filepath.Join(t.TempDir(), "port-specs.json")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := ptspec.UseFile(p); err != nil {
			t.Fatal(err)
		}
	}
	useSpecs(slow)
	t.Cleanup(func() { useSpecs(ptspec.Initial()) })
	if ptspec.Limit("eth.down.rate_min") != "1" {
		t.Fatalf("eth.down.rate_min not lowered: %s", ptspec.Limit("eth.down.rate_min"))
	}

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
