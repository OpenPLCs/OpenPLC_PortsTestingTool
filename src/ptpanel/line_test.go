package ptpanel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"PortTool/src/ptreport"
	"PortTool/src/ptstages"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
)

// fakeSerial is a control port the detect tests open: silent, or answering with
// a line that is not a fixture pt.id. Reading blocks until Close, so pt.id times
// out the way a real silent port does.
type fakeSerial struct {
	data []byte
	pos  int
	done chan struct{}
	once sync.Once
}

func (f *fakeSerial) Read(p []byte) (int, error) {
	if f.pos < len(f.data) {
		n := copy(p, f.data[f.pos:])
		f.pos += n
		return n, nil
	}
	<-f.done
	return 0, io.EOF
}
func (f *fakeSerial) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeSerial) Close() error             { f.once.Do(func() { close(f.done) }); return nil }

// detectStation builds a station whose control port opens through open; the
// ST-Link look is paced off so the no-answer path never touches a programmer.
func detectStation(t *testing.T, open func(string, int) (io.ReadWriteCloser, error)) *lineStation {
	t.Helper()
	old := fixtureImage
	fixtureImage = func() (string, string) { return "", "" }
	t.Cleanup(func() { fixtureImage = old })
	s := New()
	s.Open = open
	x := &lineStation{n: 1, srv: s}
	x.control = "COM_TEST"
	x.lastSWD = time.Now()
	return x
}

// The ways a control port can fall short are told apart, each with its own one
// short word and none claiming 「no fixture firmware」 (the COM3 incident,
// 2026-12-04, decision 213, C.3.10 「接线登记」). A port in use is 占用, apart
// from a port that vanished (打不开), by the OS error code not its text; neither
// offers flashing (state stays empty, not needflash).
func TestDetectInUseIsNotFirmware(t *testing.T) {
	x := detectStation(t, func(string, int) (io.ReadWriteCloser, error) {
		return nil, serialx.ErrPortInUse
	})
	x.detect()
	v := x.view()
	if v.State != lnEmpty || v.Why.Key != "line.why.inuse" || v.WhyShort.Key != "line.st.inuse" {
		t.Fatalf("a port in use: state %q short %q why %q, want empty/line.st.inuse/line.why.inuse", v.State, v.WhyShort.Key, v.Why.Key)
	}
}

func TestDetectCannotOpenIsNotFirmware(t *testing.T) {
	x := detectStation(t, func(string, int) (io.ReadWriteCloser, error) {
		return nil, serialx.ErrPortNotFound
	})
	x.detect()
	v := x.view()
	if v.State != lnEmpty || v.Why.Key != "line.why.cant_open" || v.WhyShort.Key != "line.st.cantopen" {
		t.Fatalf("a port that vanished: state %q short %q why %q, want empty/line.st.cantopen/line.why.cant_open", v.State, v.WhyShort.Key, v.Why.Key)
	}
}

func TestDetectPortSilentIsUndecided(t *testing.T) {
	x := detectStation(t, func(string, int) (io.ReadWriteCloser, error) {
		return &fakeSerial{done: make(chan struct{})}, nil
	})
	x.detect()
	v := x.view()
	if v.State != lnNeedFlash || v.Why.Key != "line.why.no_answer" || v.WhyShort.Key != "line.st.noanswer" || v.FW != "unknown" {
		t.Fatalf("a silent port: state %q short %q why %q fw %q, want needflash/line.st.noanswer/line.why.no_answer/unknown", v.State, v.WhyShort.Key, v.Why.Key, v.FW)
	}
}

func TestDetectNonFixtureAnswer(t *testing.T) {
	x := detectStation(t, func(string, int) (io.ReadWriteCloser, error) {
		return &fakeSerial{data: []byte("hello from a sketch\r\n"), done: make(chan struct{})}, nil
	})
	x.detect()
	v := x.view()
	if v.State != lnNeedFlash || v.Why.Key != "line.why.not_fixture" || v.WhyShort.Key != "line.st.notfixture" {
		t.Fatalf("a non-fixture answer: state %q short %q why %q, want needflash/line.st.notfixture/line.why.not_fixture", v.State, v.WhyShort.Key, v.Why.Key)
	}
}

// lineOnSim runs one station on the simulated board with step ① faked: it
// passes unless fail is set.
func lineOnSim(t *testing.T, fail *atomic.Bool) (*Stations, *lineStation) {
	t.Helper()
	if _, err := simboard.Find(); err != nil {
		t.Skip("simulated board not built: ", err)
	}
	StationsFile = filepath.Join(t.TempDir(), "stations.json")
	t.Cleanup(func() { StationsFile = "" })
	// No item needs the reference board, which the simulated bench lacks;
	// the relays are off, their count having no default (C.3.6 「继电器开合」).
	StageCfgFile = filepath.Join(t.TempDir(), "stagecfg.json")
	if err := os.WriteFile(StageCfgFile, []byte(`{"ref_unused": true, "func": {"items": {"relay.cycle": {"on": false}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { StageCfgFile = "" })
	plans, _ := filepath.Abs("../plans")
	PlanDir = plans
	t.Cleanup(func() { PlanDir = "" })
	oldSecs := agingSecs
	agingSecs = func(stageCfgs) int { return 2 }
	t.Cleanup(func() { agingSecs = oldSecs })
	old := fixtureImage
	fixtureImage = func() (string, string) { return "", "" }
	t.Cleanup(func() { fixtureImage = old })
	st := &Stations{New: func(int) *Server {
		s := New()
		s.Stages[ptstages.Functional] = func(ctx context.Context) ptreport.StepResult {
			if fail.Load() {
				return ptreport.StepResult{Outcome: ptreport.OutcomeFail, Reason: "faked"}
			}
			return ptreport.StepResult{Outcome: ptreport.OutcomePass}
		}
		return s
	}}
	st.Load()
	t.Cleanup(st.Close)
	x := st.list[1].line
	x.mu.Lock()
	x.control = simboard.PortName
	x.mu.Unlock()
	return st, x
}

// pressStart waits for the wired tile and presses Start (decision 193).
func pressStart(t *testing.T, x *lineStation) {
	t.Helper()
	waitState(t, x, lnReady, 30*time.Second)
	x.act <- "start"
}

func waitState(t *testing.T, x *lineStation, want string, within time.Duration) lineTile {
	t.Helper()
	end := time.Now().Add(within)
	for time.Now().Before(end) {
		if v := x.view(); v.State == want {
			return v
		}
		time.Sleep(100 * time.Millisecond)
	}
	v := x.view()
	t.Fatalf("station stayed %q (step %d, why %v), want %q", v.State, v.Step, v.Why, want)
	return v
}

// ① passes, ② writes a two-second aging task, the board runs it, ③ reads it
// back and passes, ④ passes by default, and ⑤ stops: the simulated board has
// no ST-Link or bootloader for the user step.
func TestLineRunsThroughAging(t *testing.T) {
	var fail atomic.Bool
	_, x := lineOnSim(t, &fail)
	// Wired, ① waits for the person (decision 193).
	waitState(t, x, lnReady, 30*time.Second)
	time.Sleep(2 * time.Second)
	if v := x.view(); v.State != lnReady || v.Step != 0 {
		t.Fatalf("without Start the station went on to %q step %d", v.State, v.Step)
	}
	x.act <- "start"
	v := waitState(t, x, lnBlocked, 90*time.Second)
	if v.Step != 5 {
		t.Fatalf("blocked at step %d (why %v), want 5", v.Step, v.Why)
	}
	for i := 1; i <= 4; i++ {
		if !v.Passed[i] || v.Results[i] != "PASS" {
			t.Fatalf("step %d: passed %v result %q; all of ①-④ should have passed (%v)", i, v.Passed[i], v.Results[i], v.Results)
		}
	}
	if v.Why.Key != "go.full.user_sim" {
		t.Fatalf("why = %v, want the simulated board's user-step reason", v.Why)
	}
}

// A board with saved progress also waits for Start, then resumes at the first
// step not passed (decision 193).
func TestLineWithProgressWaitsForStart(t *testing.T) {
	var fail atomic.Bool
	_, x := lineOnSim(t, &fail)
	waitState(t, x, lnReady, 30*time.Second)
	x.set(func(t *lineTile) { t.Passed[1], t.Passed[2], t.Passed[3] = true, true, true })
	x.enter(lnWire, msg{})
	waitState(t, x, lnReady, 30*time.Second)
	time.Sleep(2 * time.Second)
	if v := x.view(); v.State != lnReady || v.Step != 0 {
		t.Fatalf("with progress and no Start the station went on to %q step %d", v.State, v.Step)
	}
	x.act <- "start"
	v := waitState(t, x, lnBlocked, 60*time.Second)
	if v.Step != 5 || v.Results[1] != "" {
		t.Fatalf("after Start: step %d results %v; want ①-③ skipped, ④ passed, blocked at 5", v.Step, v.Results)
	}
}

// A task that cannot pass: ③ fails with the board's first failure record.
func TestLineAgingFailureFailsStepThree(t *testing.T) {
	var fail atomic.Bool
	_, x := lineOnSim(t, &fail)
	old := agingSpec[3]
	t.Cleanup(func() { agingSpec[3] = old })
	agingSpec[3].Step = "sdram-stress" // rtc.read judged by the SDRAM sweep's fields: never holds
	agingSpec[3].Target, agingSpec[3].Args = "rtc.read", ""
	pressStart(t, x)
	v := waitState(t, x, lnFail, 90*time.Second)
	if v.Step != 3 || v.Results[3] != "FAIL" || v.Why.Key != "line.why.age_failed" {
		t.Fatalf("failed at step %d with %v, why %v; want ③ FAIL from the board's record", v.Step, v.Results, v.Why)
	}
	if first, _ := v.Why.Args["first"].(string); !strings.Contains(first, "code=4") {
		t.Fatalf("first failure %q should name LED code 4", first)
	}
}

func TestLineFailContinueRestart(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	_, x := lineOnSim(t, &fail)
	pressStart(t, x)
	v := waitState(t, x, lnFail, 60*time.Second)
	if v.Step != 1 || v.Results[1] != "FAIL" {
		t.Fatalf("failed at step %d with %v, want step 1 FAIL", v.Step, v.Results)
	}
	// Continue redoes the failed step; still failing, it stops there again.
	x.act <- "continue"
	time.Sleep(300 * time.Millisecond)
	waitState(t, x, lnFail, 30*time.Second)
	// Fixed, restart clears the progress and waits for Start again; then ①
	// through aging to the user step.
	fail.Store(false)
	x.act <- "restart"
	v = waitState(t, x, lnReady, 30*time.Second)
	if len(v.Passed) != 0 || len(v.Results) != 0 || v.Step != 0 || v.LED {
		t.Fatalf("after restart: passed %v results %v step %d led %v; want all cleared", v.Passed, v.Results, v.Step, v.LED)
	}
	x.act <- "start"
	v = waitState(t, x, lnBlocked, 60*time.Second)
	if v.Step != 5 {
		t.Fatalf("after restart blocked at step %d, want 5", v.Step)
	}
}

func TestLinePauseAndRemove(t *testing.T) {
	var fail atomic.Bool
	_, x := lineOnSim(t, &fail)
	pressStart(t, x)
	waitState(t, x, lnBlocked, 90*time.Second)
	x.act <- "pause"
	time.Sleep(300 * time.Millisecond)
	if !x.view().Paused {
		t.Fatal("pause did not stick")
	}
	x.act <- "remove"
	time.Sleep(300 * time.Millisecond)
	if v := x.view(); v.State != lnEmpty || v.Paused {
		t.Fatalf("after remove: state %q paused %v, want empty and not paused", v.State, v.Paused)
	}
}

// Start over from "aging task written": the board's task is cleared and the
// tile waits for Start (decision 193).
func TestLineRestartFromAgingHandOff(t *testing.T) {
	var fail atomic.Bool
	_, x := lineOnSim(t, &fail)
	agingSecs = func(stageCfgs) int { return 600 }
	pressStart(t, x)
	waitState(t, x, lnAgeGo, 60*time.Second)
	if a, err := x.readAging(); err != nil || a.State == "none" {
		t.Fatalf("no aging task on the board after ②: %+v %v", a, err)
	}
	x.act <- "restart"
	v := waitState(t, x, lnReady, 30*time.Second)
	if len(v.Passed) != 0 || v.Step != 0 {
		t.Fatalf("after restart: passed %v step %d; want cleared", v.Passed, v.Step)
	}
	if a, err := x.readAging(); err != nil || a.State != "none" {
		t.Fatalf("after restart the board still holds %+v (%v)", a, err)
	}
}

// A failed flash keeps its reason up while detect keeps finding the old
// firmware; any other reason is replaced (PORTTOOL-FLOW.md C.3.10).
func TestLineFlashFailureStaysShown(t *testing.T) {
	x := &lineStation{}
	x.enter(lnNeedFlash, m("line.why.flash_failed", "detail", "sn not found"))
	x.needFlash(m("line.why.old_fw", "have", "0.18.10", "want", "0.18.11"))
	if k := x.view().Why.Key; k != "line.why.flash_failed" {
		t.Fatalf("after detect: why %q, want the flash failure kept", k)
	}

	x.enter(lnNeedFlash, m("line.why.blank"))
	x.needFlash(m("line.why.old_fw", "have", "0.18.10", "want", "0.18.11"))
	if k := x.view().Why.Key; k != "line.why.old_fw" {
		t.Fatalf("without a failure: why %q, want old_fw", k)
	}
}

func TestLineBoardLeft(t *testing.T) {
	const uid = "003A00363432510339393938"
	id := []string{"OK uid=003a00363432510339393938 porttool=0.18.12"}
	if left, n := boardLeft(uid, id, nil, 1); left || n != 0 {
		t.Errorf("same board after a miss: left=%v missed=%d", left, n)
	}
	other := []string{"OK uid=111111111111111111111111 porttool=0.18.12"}
	if left, _ := boardLeft(uid, other, nil, 0); !left {
		t.Error("another board was not taken as the first one leaving")
	}
	left, n := boardLeft(uid, nil, errors.New("timeout"), 0)
	if left || n != 1 {
		t.Errorf("one miss: left=%v missed=%d", left, n)
	}
	if left, _ = boardLeft(uid, nil, errors.New("timeout"), n); !left {
		t.Error("two misses in a row did not count as gone")
	}
}

// A step that asks a person (DO drop, PWM: user 2026-12-14) shows the
// question on its tile; the big screen answers it through /api/line/ask.
func TestLineTileAsksThePerson(t *testing.T) {
	var fail atomic.Bool
	st, x := lineOnSim(t, &fail)
	srv := st.list[1].srv
	srv.Stages[ptstages.Functional] = func(ctx context.Context) ptreport.StepResult {
		r, err := srv.ask(ctx, askQuestion{Item: "dout.square", Kind: "yes_no", Text: m("lib.ask.dout.square")})
		if err != nil || r.Yes == nil || !*r.Yes {
			return ptreport.StepResult{Outcome: ptreport.OutcomeFail, Reason: "operator_no"}
		}
		return ptreport.StepResult{Outcome: ptreport.OutcomePass}
	}
	pressStart(t, x)
	var q map[string]any
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) {
		if q = x.view().Ask; q != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if q == nil || q["item"] != "dout.square" || q["kind"] != "yes_no" {
		t.Fatalf("tile ask %v, want the PWM question", q)
	}
	h := st.Handler()
	post := func(body string) map[string]any {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/line/ask", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if out := post(`{"n":1,"id":9999,"yes":true}`); out["ok"] == true {
		t.Error("an answer to a question that is not asked was taken")
	}
	if out := post(fmt.Sprintf(`{"n":1,"id":%d,"yes":true}`, int(q["id"].(float64)))); out["ok"] != true {
		t.Fatalf("answer refused: %v", out)
	}
	end = time.Now().Add(30 * time.Second)
	for time.Now().Before(end) && !x.view().Passed[1] {
		time.Sleep(100 * time.Millisecond)
	}
	if v := x.view(); !v.Passed[1] || v.Ask != nil {
		t.Fatalf("after yes: passed %v, ask %v", v.Passed, v.Ask)
	}
}
