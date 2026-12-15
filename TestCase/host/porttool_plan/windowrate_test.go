package testcase

// A plan's eth download step judges the windowed rate, not the whole-step
// average: the slow start inside the warm-up must not drag it down, which is
// why the plan and T4-11 (ethload) measured the same board differently before
// (72.7 vs 84-90 Mbit/s, decision 254, PORTTOOL-FLOW.md B.9).

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptplan"
	"PortTool/src/ptreport"
	"PortTool/src/ptseq"
)

// rampBoard emits eth frames whose rx_bytes ramps slowly for the first second
// of movement, then runs at 125000 bytes per 500 ms of board time (2000
// kbit/s). Board time is tick=1000+500*i; frame i's rx_bytes is rampBytes(i).
func rampBoard(t *testing.T) *ptboard.Board {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	var fake *scriptBoard
	fake = newScriptBoard(t, func(cmd string, nth int) ([]string, []string) {
		if lines, ok := standardReplies(cmd); ok {
			return lines, nil
		}
		if strings.HasPrefix(cmd, "pt.start eth mode=sink") {
			go func() {
				for i := 0; ; i++ {
					select {
					case <-done:
						return
					case <-time.After(30 * time.Millisecond):
					}
					fake.emit(fmt.Sprintf("!eth t=%d seq=0 rx=0 miss=0 ip=127.0.0.1 link=1 conn=1 mode=sink port=5000"+
						" rx_bytes=%d tx_bytes=0 kbps=0 drop=0", 1000+500*i, rampBytes(i)))
				}
			}()
			return []string{"OK started eth"}, nil
		}
		return []string{"ERR unexpected " + cmd}, nil
	})
	b := ptboard.New(fake, 0)
	t.Cleanup(func() { b.Close() })
	return b
}

func rampBytes(i int) int {
	switch {
	case i == 0:
		return 0 // baseline, nothing moved
	case i <= 2:
		return 5000 * i // 5000, 10000: the slow start
	default:
		return 10000 + 125000*(i-2) // 135000, 260000, ... at 2000 kbit/s
	}
}

func TestSinkStepJudgesTheWindowedRateNotTheSlowStart(t *testing.T) {
	// warm-up 1 s covers the ramp (anchor at tick 1000; window opens at tick
	// 2000 = frame 2), window 2 s ends at tick 4000 = frame 6.
	plan, err := ptplan.Parse([]byte(`{"schema":1,"name":"win","limit_version":"t","steps":[
  {"id":"eth-down","type":"PtSession","port":"eth","frames":10,"timeout_ms":8000,
   "warmup_s":1,"measure_s":2,
   "params":{"mode":"sink","port":5000,"period":500},"peer":{"tcp":"auto"},
   "checks":[{"field":"down_kbps","op":"range","min":2000}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	peer := newLinkPeer(false)
	runner := &ptseq.Runner{Board: rampBoard(t), Sleep: func(time.Duration) {}, ToolVersion: "test",
		OpenPeer: func(kind, addr string, baud int) (io.ReadWriteCloser, error) { return peer, nil },
		FindCDC:  noCDC}
	rep, err := runner.Run(plan)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	st := rep.Steps[0]
	att := st.Attempts[len(st.Attempts)-1]
	if st.Outcome != ptreport.OutcomePass {
		t.Fatalf("outcome %s (%s), want PASS - the windowed rate should clear 2000: %v", st.Outcome, att.Err, att.Extra)
	}
	// Window frame 2 (10000 B, tick 2000) to frame 6 (510000 B, tick 4000):
	// 500000 B over 2000 ms = 2000 kbit/s. Measuring from the first moving
	// frame would read ~1616 and fail the min.
	if got := att.Extra[ptseq.RateDown]; got != "2000" {
		t.Errorf("down_kbps = %q, want 2000 (the slow start before the window must not count): %v", got, att.Extra)
	}
}
