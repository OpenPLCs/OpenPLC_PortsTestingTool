package testcase

// The loop-back harness (decisions 191, 197, PORTTOOL-FLOW.md C.3.8): the
// board under test is its own reference board on the harness of decision 188.
//
// Bench: one simulated board that simboard.SelfLink wires onto itself (DOn and
// RYn on -> DIn for n = 1..6, DO7 / DO8 straight; AOn current -> AIn), the
// same board left unwired, or two linked simulated boards with only the
// digital group looped. None sees a real harness, contact or load.

import (
	"context"
	"errors"
	"testing"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptreport"
	"PortTool/src/ptseq"
	"PortTool/src/simboard"
)

func loopEngine(t *testing.T, b *ptboard.Board, wire func(bool, bool) func(), id string) *ptlib.Engine {
	t.Helper()
	e := doutEngine(t, b, nil, id, func(q ptlib.Question) ptlib.Answer {
		t.Errorf("a person was asked on the harness: %+v", q)
		return ptlib.Answer{}
	})
	e.Runner = func() *ptseq.Runner { return &ptseq.Runner{Board: b, OpenPeer: refusePeer, FindCDC: noCDC} }
	e.RD, e.SelfWire = true, wire
	return e
}

func TestLoopBackPassesDIDOAndRelaysOnOneWiredSimulatedBoard(t *testing.T) {
	b, rw := openSimRaw(t)
	for _, p := range []ptlib.Pick{
		{ID: "din.level", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1,2,7"}},
		{ID: "dout.load", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1,2,3,4,5,6,7,8"}},
		{ID: "relay.cycle", On: true, Peer: ptitems.PeerSelf,
			Params: map[string]string{"ch": "1,2", "close": "1000", "open": "1000", "count": "2", "by": "gap"}},
	} {
		t.Run(p.ID, func(t *testing.T) {
			e := loopEngine(t, b, func(d, a bool) func() { return simboard.SelfLink(rw, d, a) }, p.ID)
			rep, err := e.Run(context.Background(), []ptlib.Pick{p}, 0)
			if err != nil {
				t.Fatal(err)
			}
			if o, st := outcomes(rep)[p.ID], chainState(e, p.ID); o != ptreport.OutcomePass {
				t.Fatalf("%s on the harness: %s / %q %s", p.ID, o, st.Reason, st.Detail)
			}
		})
	}
}

func TestLoopBackFailsWhenNoHarnessIsWired(t *testing.T) {
	b, _ := openSimRaw(t)
	e := loopEngine(t, b, nil, "din.level")
	rep, err := e.Run(context.Background(), []ptlib.Pick{{ID: "din.level", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if o, st := outcomes(rep)["din.level"], chainState(e, "din.level"); o != ptreport.OutcomeFail || st.Reason != ptlib.ReasonCheckChain {
		t.Fatalf("got %s / %q, want FAIL / %s", o, st.Reason, ptlib.ReasonCheckChain)
	}
}

func TestLoopBackAO1ReadsBackOnAI1OfTheSameBoard(t *testing.T) {
	b, rw := openSimRaw(t)
	asked := 0
	e := refAnalogEngine(t, b, nil, nil, &asked)
	e.Runner = func() *ptseq.Runner { return &ptseq.Runner{Board: b} }
	e.RD, e.SelfWire = true, func(d, a bool) func() { return simboard.SelfLink(rw, d, a) }
	_, st := runOne(t, e, ptlib.Pick{ID: "aout.out1", On: true, Peer: ptitems.PeerSelf})
	if st.Outcome != ptreport.OutcomePass || asked != 0 {
		t.Fatalf("aout.out1 on the harness: %s (%s %s), asked %d; want PASS, nobody asked", st.Outcome, st.Reason, st.Detail, asked)
	}
}

// AI2 reads what this board's own AO2 drives through its own k, b.
func TestLoopBackAI2ReadsTheSameBoardsAO2(t *testing.T) {
	b, rw := openSimRaw(t)
	asked := 0
	e := refAnalogEngine(t, b, nil, nil, &asked)
	e.Runner = func() *ptseq.Runner { return &ptseq.Runner{Board: b} }
	e.RD, e.SelfWire = true, func(d, a bool) func() { return simboard.SelfLink(rw, d, a) }
	_, st := runOne(t, e, ptlib.Pick{ID: "ain.read2", On: true, Peer: ptitems.PeerSelf})
	if st.Outcome != ptreport.OutcomePass || asked != 0 {
		t.Fatalf("ain.read2 on the harness: %s (%s %s), asked %d; want PASS, nobody asked", st.Outcome, st.Reason, st.Detail, asked)
	}
}

// DI, DO and relays all on the harness in one run, untimed and timed: the
// DI and DO walks run first, then the relays count on this board's own DI.
func TestLoopBackDigitalGroupTogetherInOneRun(t *testing.T) {
	for _, d := range []time.Duration{0, time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			b, rw := openSimRaw(t)
			e := loopEngine(t, b, func(dg, a bool) func() { return simboard.SelfLink(rw, dg, a) }, "din.level")
			e.Items = append(e.Items, catalogueItem(t, "dout.load"), catalogueItem(t, "relay.cycle"))
			rep, err := e.Run(context.Background(), []ptlib.Pick{
				{ID: "din.level", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1,2,7"}},
				{ID: "dout.load", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1,2,7"}},
				{ID: "relay.cycle", On: true, Peer: ptitems.PeerSelf,
					Params: map[string]string{"ch": "1,2", "close": "1000", "open": "1000", "count": "1", "by": "gap"}},
			}, d)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []string{"din.level", "dout.load", "relay.cycle"} {
				if o, st := outcomes(rep)[id], chainState(e, id); o != ptreport.OutcomePass {
					t.Errorf("%s: %s / %q %s, want PASS", id, o, st.Reason, st.Detail)
				}
			}
			end := map[string]time.Time{}
			var relay time.Time
			for _, s := range rep.Steps {
				end[s.ID] = s.StartedAt.Add(time.Duration(s.DurationMS) * time.Millisecond)
				if s.ID == "relay.cycle" {
					relay = s.StartedAt
				}
			}
			for _, id := range []string{"din.level", "dout.load"} {
				if relay.Before(end[id]) {
					t.Errorf("the relays started at %s, before %s ended at %s", relay, id, end[id])
				}
			}
		})
	}
}

// A harness group is wired one way: the harness on one of its items and the
// reference board or an outside instrument on another is refused (decision 197).
func TestLoopBackGroupRefusesAnotherPeer(t *testing.T) {
	b, fake := doutBoard(t)
	e := doutEngine(t, b, nil, "dout.load", func(ptlib.Question) ptlib.Answer { return ptlib.Answer{} })
	e.Items = append(e.Items, catalogueItem(t, "relay.cycle"), catalogueItem(t, "din.expect"))
	self := ptlib.Pick{ID: "dout.load", On: true, Peer: ptitems.PeerSelf}
	for _, other := range []ptlib.Pick{
		{ID: "relay.cycle", On: true, Peer: ptitems.PeerRef},
		{ID: "din.expect", On: true, Peer: ptitems.PeerExt, Params: map[string]string{ptitems.ParamHigh: "none"}},
	} {
		var pe *ptlib.PickError
		if _, err := e.Run(context.Background(), []ptlib.Pick{self, other}, 0); !errors.As(err, &pe) || pe.Code != ptlib.ReasonBadPeer {
			t.Errorf("harness beside %s on %s: %v, want a %s refusal", other.Peer, other.ID, err, ptlib.ReasonBadPeer)
		}
	}
	if len(fake.commands()) != 0 {
		t.Errorf("the board was touched: %v", fake.commands())
	}
}

// Outside R&D, the digital group on the harness and AO on the reference board
// run in one run, each item with its own reference side (decision 197).
func TestLoopBackDigitalBesideReferenceAnalogInOneRun(t *testing.T) {
	a, r, err := simboard.OpenPair("sim", "sim", 0)
	if errors.Is(err, simboard.ErrNotBuilt) {
		t.Skip("simulated board not built: start.sh sim")
	}
	if err != nil {
		t.Fatal(err)
	}
	dut, ref := ptboard.New(a, 0), ptboard.New(r, 0)
	t.Cleanup(func() { dut.Close(); ref.Close() })
	e := doutEngine(t, dut, ref, "dout.load", func(q ptlib.Question) ptlib.Answer {
		t.Errorf("a person was asked: %+v", q)
		return ptlib.Answer{}
	})
	e.Items = append(e.Items, catalogueItem(t, "aout.out1"))
	e.Analog, e.RefAnalog = identity(true), identity(true)
	e.SelfWire = func(d, an bool) func() { return simboard.SelfLink(a, d, an) }
	rep, err := e.Run(context.Background(), []ptlib.Pick{
		{ID: "dout.load", On: true, Peer: ptitems.PeerSelf, Params: map[string]string{"ch": "1,2,7"}},
		{ID: "aout.out1", On: true, Peer: ptitems.PeerRef},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dout.load", "aout.out1"} {
		if o, st := outcomes(rep)[id], chainState(e, id); o != ptreport.OutcomePass {
			t.Errorf("%s: %s / %q %s, want PASS", id, o, st.Reason, st.Detail)
		}
	}
}
