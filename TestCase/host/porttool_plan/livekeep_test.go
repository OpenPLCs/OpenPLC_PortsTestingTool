package testcase

// R&D port pages run side by side: card sessions stay open across pages
// (decision 204), and every page's run, timed or not, has a place of its own
// unless two need the same port (decision 205, PORTTOOL-FLOW.md C.3.6 「换端口」).

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"PortTool/src/calstore"
	"PortTool/src/portmap"
	"PortTool/src/ptpanel"
	"PortTool/src/simboard"
)

func simLibPanel(t *testing.T) *httptest.Server {
	t.Helper()
	if _, err := simboard.Find(); err != nil {
		t.Skip("simulated board not built: start.sh sim")
	}
	was := ptpanel.PlanDir
	ptpanel.PlanDir = filepath.Join("..", "..", "..", "src", "plans")
	t.Cleanup(func() { ptpanel.PlanDir = was })
	portmap.File = filepath.Join(t.TempDir(), "porttool_ports.json")
	t.Cleanup(func() { portmap.File = "" })
	calstore.Dir = t.TempDir()
	t.Cleanup(func() { calstore.Dir = "" })
	p := ptpanel.New()
	srv := httptest.NewServer(p.Handler())
	t.Cleanup(func() { srv.Close(); p.Close() })
	if r := postJSON(t, srv, "/api/connect", map[string]any{"port": "sim"}); r["error"] != nil {
		t.Fatalf("connect: %v", r)
	}
	return srv
}

func openPorts(j map[string]any) string {
	var out []string
	for _, p := range j["open"].([]any) {
		out = append(out, p.(string))
	}
	return strings.Join(out, ",")
}

func errKey(r map[string]any) string {
	b, _ := json.Marshal(r["error"])
	var x struct {
		T string `json:"$t"`
	}
	_ = json.Unmarshal(b, &x)
	return x.T
}

func startLive(t *testing.T, srv *httptest.Server, id string, also ...string) {
	t.Helper()
	items := []any{map[string]any{"id": id, "on": true, "peer": "human"}}
	for _, a := range also {
		items = append(items, map[string]any{"id": a, "on": false})
	}
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": items}); r["started"] != true {
		t.Fatalf("%s refused: %v", id, r)
	}
}

func TestCardSessionsStayOpenTogetherAndBesideOtherPorts(t *testing.T) {
	srv := simLibPanel(t)
	startLive(t, srv, "dout.manual", "dout.load", "dout.blink", "dout.square")
	startLive(t, srv, "din.quad", "din.level")
	j := waitLib(t, srv, "both card sessions", func(j map[string]any) bool {
		st := j["states"].(map[string]any)
		run := func(id string) bool { s, _ := st[id].(map[string]any); return s != nil && s["running"] == true }
		return run("dout.manual") && run("din.quad")
	})
	if got := openPorts(j); got != "din,dout" || j["running"] != false {
		t.Fatalf("open %q running %v, want din,dout and no ordinary run", got, j["running"])
	}

	// A second run on a page that runs, a run needing a port another page holds: refused.
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": []any{
		map[string]any{"id": "dout.manual", "on": true, "peer": "human"}}}); errKey(r) != "lib.err.port_busy" {
		t.Errorf("second DO session: %v", r)
	}
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": []any{
		map[string]any{"id": "din.level", "on": true}}}); errKey(r) != "lib.err.port_busy" {
		t.Errorf("run on the open DI page: %v", r)
	}
	// On the loop-back harness the relays drive this board's DI.
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": []any{
		map[string]any{"id": "relay.cycle", "on": true, "peer": "self",
			"params": map[string]any{"ch": "1", "close": "1000", "open": "1000", "count": "1", "by": "gap"}}}}); errKey(r) != "lib.err.live_port" {
		t.Errorf("loop-back relays beside the open DI: %v", r)
	}

	// A timed run on another port goes ahead; stopping it leaves the sessions open.
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "1", "items": []any{
		map[string]any{"id": "temp.read", "on": true}}}); r["started"] != true {
		t.Fatalf("timed run beside open sessions: %v", r)
	}
	j = waitLib(t, srv, "the timed temperature run", func(j map[string]any) bool {
		r, _ := j["runs"].(map[string]any)["temp"].(map[string]any)
		return r != nil && r["left_s"] != nil
	})
	postJSON(t, srv, "/api/lib/stop", map[string]any{"port": "temp"})
	j = waitLib(t, srv, "the timed run to stop", func(j map[string]any) bool { return j["runs"].(map[string]any)["temp"] == nil })
	if got := openPorts(j); got != "din,dout" {
		t.Fatalf("stopping the timed run closed a card session: open %q", got)
	}
	// An ordinary run on a port with no session goes ahead beside them.
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": []any{
		map[string]any{"id": "temp.read", "on": true}}}); r["started"] != true {
		t.Fatalf("temperature beside the card sessions: %v", r)
	}
	waitLib(t, srv, "the temperature run", func(j map[string]any) bool {
		s, _ := j["states"].(map[string]any)["temp.read"].(map[string]any)
		return j["running"] == false && s != nil && s["outcome"] != nil && s["outcome"] != ""
	})
	if got := openPorts(getJSON(t, srv, "/api/lib")); got != "din,dout" {
		t.Fatalf("the temperature run closed a card session: open %q", got)
	}

	// Each card ends its own session.
	for _, id := range []string{"dout.manual", "din.quad"} {
		if r := postJSON(t, srv, "/api/lib/live", map[string]any{"id": id, "op": "end"}); r["error"] != nil {
			t.Fatalf("end %s: %v", id, r)
		}
	}
	waitLib(t, srv, "both sessions ended", func(j map[string]any) bool { return openPorts(j) == "" })
}

func TestCardSessionOpensWhileAnOrdinaryRunWaits(t *testing.T) {
	srv := simLibPanel(t)
	if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "once", "items": []any{
		map[string]any{"id": "led.blink", "on": true}}}); r["started"] != true {
		t.Fatalf("led.blink refused: %v", r)
	}
	ask := waitLib(t, srv, "the LED question", func(j map[string]any) bool { return j["ask"] != nil })["ask"].(map[string]any)
	startLive(t, srv, "dout.manual", "dout.load", "dout.blink", "dout.square")
	postJSON(t, srv, "/api/ask", map[string]any{"id": ask["id"], "yes": true})
	j := waitLib(t, srv, "the LED run to end", func(j map[string]any) bool { return j["running"] == false })
	if got := openPorts(j); got != "dout" {
		t.Fatalf("open %q after the LED run, want dout", got)
	}
	postJSON(t, srv, "/api/lib/live", map[string]any{"id": "dout.manual", "op": "end"})
	waitLib(t, srv, "the DO session to end", func(j map[string]any) bool { return openPorts(j) == "" })
}

// Two timed runs share the board's deadman: stopping one leaves the other
// running and the deadman armed; the last one disarms it (decision 205).
func TestTimedRunsOnTwoPortsRunTogether(t *testing.T) {
	srv := simLibPanel(t)
	for _, id := range []string{"temp.read", "sdram.hold"} {
		if r := postJSON(t, srv, "/api/lib/start", map[string]any{"stage": "rd", "duration": "1", "items": []any{
			map[string]any{"id": id, "on": true}}}); r["started"] != true {
			t.Fatalf("%s refused: %v", id, r)
		}
	}
	running := func(j map[string]any, id string) bool {
		s, _ := j["states"].(map[string]any)[id].(map[string]any)
		return s != nil && s["running"] == true
	}
	waitLib(t, srv, "both timed runs", func(j map[string]any) bool { return running(j, "temp.read") && running(j, "sdram.hold") })
	postJSON(t, srv, "/api/lib/stop", map[string]any{"port": "temp"})
	j := waitLib(t, srv, "the temperature run to stop", func(j map[string]any) bool { return j["runs"].(map[string]any)["temp"] == nil })
	time.Sleep(3 * time.Second) // past a deadman renewal
	j = getJSON(t, srv, "/api/lib")
	if !running(j, "sdram.hold") || j["runs"].(map[string]any)["sdram"] == nil {
		t.Fatalf("stopping the temperature run stopped the SDRAM run: %v", j["states"])
	}
	if st := getJSON(t, srv, "/api/state"); st["run"] == nil {
		t.Fatal("the deadman was disarmed while the SDRAM run still ran")
	}
	postJSON(t, srv, "/api/lib/stop", map[string]any{"port": "sdram"})
	waitLib(t, srv, "the SDRAM run to stop", func(j map[string]any) bool { return len(j["runs"].(map[string]any)) == 0 })
	if st := getJSON(t, srv, "/api/state"); st["run"] != nil {
		t.Fatalf("the deadman stayed armed after the last timed run: %v", st["run"])
	}
}
