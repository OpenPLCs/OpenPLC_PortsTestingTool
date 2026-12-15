package ptpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"PortTool/src/calstore"
	"PortTool/src/ptboard"
	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
	"PortTool/src/ptstages"
)

// No board and no simulated board: the item runner and the timed part's clock
// are fakes. The real runner driving a board is covered by its own tests and T4-02.

func cfgGoldenCaps(t *testing.T) ptproto.Caps {
	t.Helper()
	raw, err := os.ReadFile("../../TestCase/host/porttool_caps/caps_golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(strings.Split(string(raw), ">>> ")[1], "\n")[1:] {
		if l = strings.TrimRight(l, "\r"); l != "" && !strings.HasPrefix(l, "TEST ") {
			lines = append(lines, l)
		}
	}
	c, err := ptproto.ParseCaps(lines)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func useTempStageCfg(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "porttool_stagecfg.json")
	StageCfgFile = p
	t.Cleanup(func() { StageCfgFile = "" })
	return p
}

func postCfg(t *testing.T, h http.Handler, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/stagecfg", bytes.NewReader(b)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return out
}

func getCfg(t *testing.T, h http.Handler) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/stagecfg", nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestStageCfgSurvivesARestart(t *testing.T) {
	useTempStageCfg(t)
	off := false
	cfg := stageCfg{Duration: "2", PortsOff: map[string]bool{"knx": true},
		Items: map[string]itemCfg{"temp.read": {On: &off}, "aout.out1": {Peer: ptitems.PeerHuman, Points: []float64{4, 12, 20}},
			"rs485.peer": {Params: map[string]string{"baud": "9600"}}}}
	if out := postCfg(t, New().Handler(), map[string]any{"stage": "aging", "cfg": cfg}); out["error"] != nil {
		t.Fatalf("refused: %v", out["error"])
	}
	got := getCfg(t, New().Handler()) // a fresh server reads the file
	b, _ := json.Marshal(got["aging"])
	var back stageCfg
	_ = json.Unmarshal(b, &back)
	if back.Duration != "2" || !back.PortsOff["knx"] || back.Items["temp.read"].On == nil ||
		back.Items["rs485.peer"].Params["baud"] != "9600" || back.Items["aout.out1"].Peer != ptitems.PeerHuman ||
		len(back.Items["aout.out1"].Points) != 3 {
		t.Fatalf("not remembered: %s", b)
	}
	if f, _ := got["func"].(map[string]any); f["duration"] != "once" {
		t.Errorf("untouched functional config lost its default: %v", got["func"])
	}
}

func TestStageCfgRefusesBadConfigurations(t *testing.T) {
	path := useTempStageCfg(t)
	// A once-only item and a repeatable one of the same group run one after
	// the other: both ticked by default, and saving both is fine (decision 128).
	var f stageCfgs
	for _, id := range []string{"usb.info", "usb.xfer"} {
		it, _ := catalogueItem(id)
		if !f.Func.on(ptitems.Func, it, false) {
			t.Errorf("%s not ticked by default", id)
		}
	}
	on := true
	out := postCfg(t, New().Handler(), map[string]any{"stage": "func",
		"cfg": stageCfg{Items: map[string]itemCfg{"usb.info": {On: &on}, "usb.xfer": {On: &on}}}})
	if out["error"] != nil {
		t.Fatalf("USB enumeration and transfer together refused: %v", out["error"])
	}
	_ = os.Remove(path)
	for _, bad := range []stageCfg{
		{Duration: "7"},
		{Items: map[string]itemCfg{"can.ext": {}}},                                       // R&D only
		{Items: map[string]itemCfg{"din.level": {Peer: ptitems.PeerPC}}},                 // not a peer it has
		{Items: map[string]itemCfg{"din.level": {Params: map[string]string{"mv": "1"}}}}, // not its parameter
		{Items: map[string]itemCfg{"aout.out1": {Points: []float64{1, 2}}}},              // a walk takes 3-5 points
		{Items: map[string]itemCfg{"temp.read": {Points: []float64{1, 2, 3}}}},           // not an AI / AO item
	} {
		if out := postCfg(t, New().Handler(), map[string]any{"stage": "func", "cfg": bad}); out["error"] == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestParamsAreCheckedAgainstTheBoardsLimits(t *testing.T) {
	useTempStageCfg(t)
	s := New()
	s.caps, s.board = cfgGoldenCaps(t), new(ptboard.Board)
	out := postCfg(t, s.Handler(), map[string]any{"stage": "func",
		"cfg": stageCfg{Items: map[string]itemCfg{"rs485.peer": {Params: map[string]string{"baud": "1234"}}}}})
	if e, _ := json.Marshal(out["error"]); !strings.Contains(string(e), "go.stagecfg.param_limit") {
		t.Fatalf("baud=1234 is not one of the board's rates, got %s", e)
	}
}

// The reference board set to unused (decisions 135, 188): what needs it starts
// unticked instead of greying the step, relays turn to an outside instrument,
// CAN to the PC; an item ticked by hand that needs the board turns to a
// person, which configWhy refuses.
func TestRefUnusedSubstitution(t *testing.T) {
	picks := stageCfg{}.picks(ptitems.Func, cfgGoldenCaps(t), true, false)
	want := map[string]ptitems.Peer{"can.peer": ptitems.PeerPC, "relay.cycle": ptitems.PeerExt}
	for _, p := range picks {
		if p.Peer == ptitems.PeerRef || p.Peer == ptitems.PeerHuman {
			t.Errorf("%s picked with %s by default", p.Item.ID, p.Peer)
		}
		if w, ok := want[p.Item.ID]; ok {
			delete(want, p.Item.ID)
			if p.Peer != w {
				t.Errorf("%s: peer %s, want %s", p.Item.ID, p.Peer, w)
			}
		}
	}
	for id := range want {
		t.Errorf("%s missing from the functional picks", id)
	}
	on := true
	byHand := stageCfg{Items: map[string]itemCfg{"din.level": {On: &on}}, Methods: map[string]ptitems.Peer{"din": ptitems.PeerRef}}
	found := false
	for _, p := range byHand.picks(ptitems.Func, cfgGoldenCaps(t), true, false) {
		if p.Item.ID == "din.level" {
			found = true
			if p.Peer != ptitems.PeerHuman || p.Note == "" {
				t.Errorf("din.level ticked by hand: peer %s note %q, want a person with a note", p.Peer, p.Note)
			}
		}
	}
	if !found {
		t.Error("din.level ticked by hand is not picked")
	}
	for _, p := range (stageCfg{}).picks(ptitems.Func, cfgGoldenCaps(t), false, true) {
		if p.Item.ID == "din.level" && p.Peer != ptitems.PeerRef {
			t.Error("substituted although the reference board is in use")
		}
	}
	// Not connected either: still the reference board, never a person; the
	// step is refused instead (decision 129).
	for _, p := range (stageCfg{}).picks(ptitems.Func, cfgGoldenCaps(t), false, false) {
		if p.Item.ID == "din.level" && p.Peer != ptitems.PeerRef {
			t.Errorf("din.level with no reference board connected: peer %s, want ref", p.Peer)
		}
	}
	useTempStageCfg(t)
	tr := true
	out := postCfg(t, New().Handler(), map[string]any{"ref_unused": tr})
	if sub, _ := out["subst"].(map[string]any); sub["din.level"] == nil {
		t.Errorf("the page is not told what the card should say: %v", out["subst"])
	}
}

// Decision 196: each DI / AI / DO / relay port runs one test method in the
// functional and user-level tests; the other method's items are kept but not run.
func TestTestMethodPerPort(t *testing.T) {
	var c stageCfg
	for _, x := range []struct {
		st        ptitems.Stage
		port      string
		refUnused bool
		want      ptitems.Peer
	}{
		{ptitems.Func, "din", false, ptitems.PeerRef},
		{ptitems.Func, "din", true, ptitems.PeerExt},
		{ptitems.User, "relay", true, ptitems.PeerExt},
		{ptitems.Aging, "din", true, ptitems.PeerRef},
		{ptitems.Func, "aout", true, ptitems.PeerRef},
	} {
		if got := c.method(x.st, x.port, x.refUnused); got != x.want {
			t.Errorf("%s %s unused=%v: method %s, want %s", x.st, x.port, x.refUnused, got, x.want)
		}
	}

	// Saved, loaded, and only the chosen method's ticked items picked.
	useTempStageCfg(t)
	on := true
	cfg := stageCfg{Methods: map[string]ptitems.Peer{"din": ptitems.PeerExt, "relay": ptitems.PeerExt},
		Items: map[string]itemCfg{"din.expect": {On: &on, Params: map[string]string{"high": "1"}}, "din.level": {On: &on},
			"relay.cycle": {Peer: ptitems.PeerRef}}} // a peer saved before decision 196 no longer counts
	if out := postCfg(t, New().Handler(), map[string]any{"stage": "func", "cfg": cfg}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	f := loadStageCfgs()
	if f.Func.Methods["din"] != ptitems.PeerExt || f.User.Methods["din"] != ptitems.PeerExt {
		t.Fatalf("methods not kept, or not followed by user-level: func %v user %v", f.Func.Methods, f.User.Methods)
	}
	ids := func(c stageCfg, refUnused bool) map[string]ptitems.Peer {
		got := map[string]ptitems.Peer{}
		for _, p := range c.picks(ptitems.Func, cfgGoldenCaps(t), refUnused, true) {
			got[p.Item.ID] = p.Peer
		}
		return got
	}
	got := ids(f.Func, false)
	if _, ok := got["din.level"]; ok || got["din.expect"] != ptitems.PeerExt || got["relay.cycle"] != ptitems.PeerExt {
		t.Errorf("DI and relays on the outside instrument picked %v", got)
	}
	if _, ok := got["ain.read1"]; !ok {
		t.Error("AI keeps the reference board when only DI changed")
	}
	f.Func.Methods["din"] = ptitems.PeerRef
	got = ids(f.Func, false)
	if _, ok := got["din.expect"]; ok || got["din.level"] != ptitems.PeerRef {
		t.Errorf("DI switched back to the reference board picked %v", got)
	}
	// Old file, no method saved: the default rule.
	got = ids(stageCfg{Items: cfg.Items}, true)
	if _, ok := got["din.level"]; ok || got["din.expect"] != ptitems.PeerExt {
		t.Errorf("no method saved, board unused: picked %v", got)
	}

	for _, bad := range []map[string]any{
		{"stage": "func", "cfg": stageCfg{Methods: map[string]ptitems.Peer{"din": ptitems.PeerPC}}},
		{"stage": "func", "cfg": stageCfg{Methods: map[string]ptitems.Peer{"aout": ptitems.PeerExt}}},
		{"stage": "aging", "cfg": stageCfg{Methods: map[string]ptitems.Peer{"din": ptitems.PeerExt}}},
	} {
		if out := postCfg(t, New().Handler(), bad); out["error"] == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// The full-test gate looks only at the chosen method's items (decision 196).
func TestGateIgnoresTheOtherMethod(t *testing.T) {
	useTempStageCfg(t)
	on := true
	f := loadStageCfgs()
	f.RefUnused = true
	off := false
	f.Func = stageCfg{Duration: "once", Items: map[string]itemCfg{"din.level": {On: &on}, "relay.cycle": {On: &off}}}
	if err := saveStageCfgs(f); err != nil {
		t.Fatal(err)
	}
	s := New()
	s.caps = cfgGoldenCaps(t)
	if why := s.configWhy(ptstages.Functional); why != nil {
		t.Errorf("DI on the outside instrument, yet refused over read-each-input: %v", why.English())
	}
	f.Func.Methods = map[string]ptitems.Peer{"din": ptitems.PeerRef}
	if err := saveStageCfgs(f); err != nil {
		t.Fatal(err)
	}
	if why := s.configWhy(ptstages.Functional); why == nil || why.Key != "go.full.no_auto" {
		t.Errorf("DI on the reference board while it is unused: want no_auto for read-each-input, got %v", why)
	}
}

// The relay item not filled in stops the start, not the run when it reaches
// the item (PORTTOOL-FLOW.md C.3.6 「继电器开合」「不让开始」).
func TestGateRefusesTheRelayItemNotFilledIn(t *testing.T) {
	useTempStageCfg(t)
	on := true
	f := loadStageCfgs()
	f.RefUnused = true
	f.Func = stageCfg{Duration: "once", Items: map[string]itemCfg{"relay.cycle": {On: &on}}}
	s := New()
	s.caps = cfgGoldenCaps(t)
	for _, c := range []struct {
		params map[string]string
		want   string
	}{
		{nil, "go.full.no_relay"},
		{map[string]string{"count": "3"}, "go.full.no_relay"},
		{map[string]string{"ch": "1,2", "count": "3"}, "go.full.relay_values"},
		{map[string]string{"ch": "1,2", "count": "3", "close": "2000", "open": "500"}, "go.full.relay_values"},
		{map[string]string{"ch": "1,2", "count": "3", "close": "2000", "open": "2000"}, ""},
	} {
		f.Func.Items["relay.cycle"] = itemCfg{On: &on, Params: c.params}
		if err := saveStageCfgs(f); err != nil {
			t.Fatal(err)
		}
		why := s.configWhy(ptstages.Functional)
		got := ""
		if why != nil {
			got = why.Key
		}
		if got != c.want {
			t.Errorf("relay params %v: want %q, got %q", c.params, c.want, got)
		}
	}
}

func fakePick(id string, once bool, peer ptitems.Peer) ItemPick {
	return ItemPick{Item: ptitems.Item{ID: id, Once: once}, Peer: peer}
}

// Step 2 with no duration: one by one, and the first failure ends it.
func TestFunctionalStopsAtFirstFailure(t *testing.T) {
	var ran []string
	run := func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		if timed || len(picks) != 1 {
			t.Fatalf("no duration means one pick at a time, got timed=%v n=%d", timed, len(picks))
		}
		ran = append(ran, picks[0].Item.ID)
		if picks[0].Item.ID == "b" {
			return ptreport.StepResult{Outcome: ptreport.OutcomeFail, Reason: "out of range"}
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	res := runConfig(context.Background(), run,
		[]ItemPick{fakePick("a", false, ""), fakePick("b", false, ""), fakePick("c", false, "")}, 0)
	if res.Outcome != ptreport.OutcomeFail || strings.Join(ran, ",") != "a,b" || !strings.HasPrefix(res.Reason, "b") {
		t.Fatalf("outcome %s reason %q ran %v", res.Outcome, res.Reason, ran)
	}
}

// Step 4 with 4 hours: once-only and person items first, then the rest
// together until the fake clock says the time is up - not before. Relays and
// the AO load join the timed part (decisions 123, 114); other person items do not.
func TestAgingRunsForTheConfiguredDuration(t *testing.T) {
	fire := make(chan time.Time)
	var asked time.Duration
	stageAfter = func(d time.Duration) <-chan time.Time { asked = d; return fire }
	t.Cleanup(func() { stageAfter = time.After })

	var mu sync.Mutex
	var order []string
	run := func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		mu.Lock()
		for _, p := range picks {
			order = append(order, map[bool]string{true: "T:", false: "1:"}[timed]+p.Item.ID)
		}
		mu.Unlock()
		if timed {
			select {
			case <-stageTimeUp(ctx):
			case <-ctx.Done():
			}
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	picks := []ItemPick{fakePick("eth.xfer", false, ""), fakePick("eth.link", true, ""),
		fakePick("relay.cycle", false, ptitems.PeerHuman), fakePick("temp.read", false, ""),
		{Item: ptitems.Item{ID: "aout.load", Load: true}, Peer: ptitems.PeerHuman}, fakePick("dout.load", false, ptitems.PeerHuman)}
	done := make(chan ptreport.StepResult)
	go func() { done <- runConfig(context.Background(), run, picks, 4*time.Hour) }()

	select {
	case r := <-done:
		t.Fatalf("ended before the clock ran out: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	fire <- time.Time{}
	res := <-done
	if res.Outcome != ptreport.OutcomePass || asked != 4*time.Hour {
		t.Fatalf("outcome %s, waited for %v", res.Outcome, asked)
	}
	if got := strings.Join(order, " "); got != "1:eth.link 1:dout.load T:eth.xfer T:relay.cycle T:temp.read T:aout.load" {
		t.Errorf("order %s", got)
	}

	// A timed run that ends on its own did not run for the configured time.
	early := func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	if r := runConfig(context.Background(), early, picks[:1], time.Hour); r.Outcome != ptreport.OutcomeError {
		t.Errorf("early end recorded %s", r.Outcome)
	}

	// The operator's stop is a stop, even though the runner says nothing failed.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if r := runConfig(ctx, run, picks[:1], time.Hour); r.Outcome != ptreport.OutcomeStopped {
		t.Errorf("stop recorded %s", r.Outcome)
	}
}

func TestConfigStepFromTheSavedConfig(t *testing.T) {
	useTempStageCfg(t)
	s := New()
	if s.Stages[ptstages.Functional] == nil {
		t.Fatal("step 2 is not registered")
	}
	s.RunItems = nil
	if r := s.Stages[ptstages.Functional](context.Background()); r.Outcome != ptreport.OutcomeError || !strings.Contains(r.Reason, "runner") {
		t.Errorf("no item runner should be an error, got %s %q", r.Outcome, r.Reason)
	}

	var got []string
	s.RunItems = func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		for _, p := range picks {
			got = append(got, p.Item.ID)
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	s.caps, s.board = cfgGoldenCaps(t), new(ptboard.Board)
	cfg := stageCfg{PortsOff: map[string]bool{"eth": true, "usb": true, "sd": true, "sdram": true, "din": true,
		"ain": true, "aout": true, "rs232": true, "rs485": true, "can": true, "dout": true, "relay": true, "knx": true},
		Items: map[string]itemCfg{}}
	if out := postCfg(t, s.Handler(), map[string]any{"stage": "func", "cfg": cfg}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	if r := s.Stages[ptstages.Functional](context.Background()); r.Outcome != ptreport.OutcomePass || strings.Join(got, ",") != "temp.read" {
		t.Fatalf("outcome %s ran %v", r.Outcome, got)
	}

	// Each sub-test offers only its own times; forever never (decision 125);
	// the functional test runs once only (decision 139).
	for _, c := range []struct {
		stage, dur string
		ok         bool
	}{{"aging", "forever", false}, {"aging", "once", false}, {"aging", "8", true}, {"aging", "3", true},
		{"aging", "90m", true}, {"aging", "0", false}, {"aging", "0m", false}, {"aging", "1.5", false},
		{"aging", "1001", false}, {"aging", "-2", false}, {"func", "once", true},
		{"func", "10m", false}, {"func", "1", false}, {"func", "4", false},
		// The user-level test redoes the functional one: once only too (user 2026-12-14).
		{"user", "once", true}, {"user", "30m", false}, {"user", "1", false}, {"user", "3", false}} {
		out := postCfg(t, s.Handler(), map[string]any{"stage": c.stage, "cfg": stageCfg{Duration: c.dur}})
		if (out["error"] == nil) != c.ok {
			t.Errorf("%s %q: error %v, want accepted=%v", c.stage, c.dur, out["error"], c.ok)
		}
	}
}

// A duration saved before decision 125 that the picker no longer offers reads as the default.
func TestRetiredDurationReadsAsTheDefault(t *testing.T) {
	path := useTempStageCfg(t)
	if err := os.WriteFile(path, []byte(`{"aging":{"duration":"0"},"func":{"duration":"forever"},"user":{"duration":"30m"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := loadStageCfgs()
	if f.Aging.Duration != "4" || f.Func.Duration != "once" || f.User.Duration != "once" {
		t.Errorf("got aging %q func %q user %q", f.Aging.Duration, f.Func.Duration, f.User.Duration)
	}
	// A functional time saved before decision 139 reads as single.
	if err := os.WriteFile(path, []byte(`{"func":{"duration":"30m"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := loadStageCfgs(); f.Func.Duration != "once" {
		t.Errorf("functional 30m read as %q, want once", f.Func.Duration)
	}
}

// The aging time is typed in, hours or minutes (decision 193); old hour
// values still load.
func TestAgingDurationSecs(t *testing.T) {
	for d, want := range map[string]int{"1": 3600, "8": 8 * 3600, "3": 3 * 3600, "90m": 5400, "1m": 60,
		"1000": 1000 * 3600, "1001": 0, "0": 0, "": 0, "m": 0, "1.5": 0, "2h": 0, "07": 0} {
		if got := agingDurSecs(d); got != want {
			t.Errorf("agingDurSecs(%q) = %d, want %d", d, got, want)
		}
	}
}

// Decision 139: one set of AI / AO ranges for all three configurations; a file
// without it reads as the decision-134 default, and a changed channel's test
// points go back to the new range's defaults in every configuration.
func TestSharedRanges(t *testing.T) {
	path := useTempStageCfg(t)
	if err := os.WriteFile(path, []byte(`{"ranges":{"AI1":"i","AO2":"bogus"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := loadStageCfgs()
	want := calstore.DefaultRanges()
	want["AI1"] = calstore.RangeCurrent
	for n, r := range want {
		if f.Ranges[n] != r {
			t.Errorf("%s loaded as %q, want %q", n, f.Ranges[n], r)
		}
	}
	_ = os.Remove(path)
	h := New().Handler()
	pts := map[string]itemCfg{"ain.read2": {Points: []float64{4, 12, 18}}, "ain.read1": {Points: []float64{1000, 5000, 9000}}}
	for _, st := range []string{"func", "aging"} {
		if out := postCfg(t, h, map[string]any{"stage": st, "cfg": stageCfg{Items: pts}}); out["error"] != nil {
			t.Fatalf("%s: %v", st, out["error"])
		}
	}
	out := postCfg(t, h, map[string]any{"ranges": map[string]string{"AI2": "v"}})
	if out["error"] != nil {
		t.Fatal(out["error"])
	}
	if r, _ := out["ranges"].(map[string]any); r["AI2"] != "v" || r["AI1"] != "v" {
		t.Errorf("ranges after the change: %v", out["ranges"])
	}
	if ch, _ := out["channels"].(map[string]any); ch["AI2"].(map[string]any)["unit"] != "mV" {
		t.Errorf("AI2's unit does not follow its range: %v", ch["AI2"])
	}
	f = loadStageCfgs()
	for _, c := range []stageCfg{f.Func, f.Aging} {
		if len(c.Items["ain.read2"].Points) != 0 || len(c.Items["ain.read1"].Points) != 3 {
			t.Errorf("points after AI2 changed range: %+v", c.Items)
		}
	}
	if out := postCfg(t, h, map[string]any{"ranges": map[string]string{"AI1": "i420"}}); out["error"] == nil {
		t.Error("AI1 accepted a range it cannot be soldered for")
	}
}

// A full-test step reports its share done: one per single pick, one for the timed part.
func TestRunConfigReportsProgress(t *testing.T) {
	fire := make(chan time.Time)
	stageAfter = func(time.Duration) <-chan time.Time { return fire }
	t.Cleanup(func() { stageAfter = time.After })
	var mu sync.Mutex
	var got []float64
	ctx := context.WithValue(context.Background(), progressKey{}, func(f float64) { mu.Lock(); got = append(got, f); mu.Unlock() })
	run := func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		if timed {
			<-stageTimeUp(ctx)
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	picks := []ItemPick{fakePick("eth.link", true, ""), fakePick("sdram.probe", true, ""), fakePick("temp.read", false, "")}
	go func() { time.Sleep(1300 * time.Millisecond); fire <- time.Time{} }()
	if r := runConfig(ctx, run, picks, time.Hour); r.Outcome != ptreport.OutcomePass {
		t.Fatalf("outcome %s", r.Outcome)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) < 3 || got[0] != 1.0/3 || got[1] != 2.0/3 || got[2] < 2.0/3 || got[2] > 1 {
		t.Errorf("progress %v", got)
	}
}

// In a sub-test with a duration the relays run by that duration: only the
// count is configured, each cycle is duration ÷ count, half closed and half
// open; one after another they share it (decision 123).
func TestTimedSubTestRunsRelaysByItsDuration(t *testing.T) {
	useTempStageCfg(t)
	s := New()
	var got map[string]string
	s.RunItems = func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		for _, p := range picks {
			if p.Item.ID == "relay.cycle" {
				got = p.Params
			}
		}
		if timed {
			<-stageTimeUp(ctx)
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	fire := make(chan time.Time, 1)
	fire <- time.Time{}
	stageAfter = func(time.Duration) <-chan time.Time { return fire }
	t.Cleanup(func() { stageAfter = time.After })
	s.caps, s.board = cfgGoldenCaps(t), new(ptboard.Board)
	off := map[string]bool{}
	for _, p := range ptitems.Ports {
		off[p.Port] = p.Port != "relay"
	}
	on := true
	cfg := stageCfg{Duration: "2", PortsOff: off, Items: map[string]itemCfg{"relay.cycle": {On: &on,
		Params: map[string]string{"ch": "1,2", "count": "1:2,2:4", "close": "1:5000", "open": "1:5000", "by": "gap", "order": "par"}}}}
	if out := postCfg(t, s.Handler(), map[string]any{"stage": "aging", "cfg": cfg}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	if r := s.configStep(ptitems.Aging)(context.Background()); r.Outcome != ptreport.OutcomePass {
		t.Fatalf("outcome %s %q", r.Outcome, r.Reason)
	}
	// 2 h: relay 1 two cycles of 1 h, relay 2 four of 30 min, each half closed.
	if got["close"] != "1:1800000,2:900000" || got["open"] != got["close"] || got["by"] != "time" {
		t.Errorf("parallel params %v", got)
	}
	ser := map[string]string{"ch": "1,2", "count": "1:2,2:4", "order": "ser"}
	if p := ptlib.RelayForDuration(ser, 2*time.Hour); p["close"] != "1:900000,2:450000" {
		t.Errorf("serial shares the duration: %v", p)
	}
}

// The loop-back harness as a test method (decision 197): one port of a
// harness group on it puts the whole group on it, and AO has no outside instrument.
func TestLoopBackMethodTakesTheHarnessGroup(t *testing.T) {
	c := stageCfg{Methods: map[string]ptitems.Peer{"relay": ptitems.PeerSelf, "ain": ptitems.PeerExt}}
	for port, want := range map[string]ptitems.Peer{
		"din": ptitems.PeerSelf, "dout": ptitems.PeerSelf, "relay": ptitems.PeerSelf,
		"ain": ptitems.PeerExt, "aout": ptitems.PeerRef,
	} {
		if got := c.method(ptitems.User, port, false); got != want {
			t.Errorf("%s: method %s, want %s", port, got, want)
		}
	}
	got := map[string]ptitems.Peer{}
	for _, p := range c.picks(ptitems.Func, cfgGoldenCaps(t), true, false) {
		got[p.Item.ID] = p.Peer
	}
	for _, id := range []string{"din.level", "dout.load", "relay.cycle"} {
		if got[id] != ptitems.PeerSelf {
			t.Errorf("%s with the board unused: picked %q, want it ticked on the harness", id, got[id])
		}
	}
	if _, ok := got["din.expect"]; ok {
		t.Error("din.expect picked although DI is on the harness")
	}

	useTempStageCfg(t)
	if out := postCfg(t, New().Handler(), map[string]any{"stage": "func",
		"cfg": stageCfg{Methods: map[string]ptitems.Peer{"aout": ptitems.PeerExt}}}); out["error"] == nil {
		t.Error("AO on an outside instrument was accepted")
	}
	if out := postCfg(t, New().Handler(), map[string]any{"stage": "func",
		"cfg": stageCfg{Methods: map[string]ptitems.Peer{"aout": ptitems.PeerSelf}}}); out["error"] != nil {
		t.Errorf("AO on the harness refused: %v", out["error"])
	}
}

// Decision 203: the user-level configuration is the functional one with its
// own duration (once only now, user 2026-12-14); what is posted for it
// besides the duration is dropped.
func TestUserFollowsFunc(t *testing.T) {
	useTempStageCfg(t)
	h := New().Handler()
	off, on := false, true
	fn := stageCfg{PortsOff: map[string]bool{"knx": true}, Methods: map[string]ptitems.Peer{"din": ptitems.PeerSelf},
		Items: map[string]itemCfg{"sdram.hold": {On: &on, Params: map[string]string{"wait": "2000"}}}}
	if out := postCfg(t, h, map[string]any{"stage": "func", "cfg": fn}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	us := stageCfg{Duration: "once", PortsOff: map[string]bool{"can": true}, Items: map[string]itemCfg{"sdram.hold": {On: &off}}}
	if out := postCfg(t, h, map[string]any{"stage": "user", "cfg": us}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	f := loadStageCfgs()
	want := f.Func
	want.Duration = "once"
	if !reflect.DeepEqual(f.User, want) {
		t.Fatalf("user-level %+v, want the functional one, once %+v", f.User, want)
	}
	b, err := os.ReadFile(stageCfgPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if got := string(raw["user"]); !strings.Contains(got, `"once"`) || strings.Contains(got, "items") || strings.Contains(got, "ports_off") {
		t.Errorf("file keeps more than the duration for user-level: %s", got)
	}
}
