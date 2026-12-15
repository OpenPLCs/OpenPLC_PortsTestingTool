package testcase

// knx.ext, the board and this PC's KNX interface writing to each other
// (decision 246), now part of the functional and user-level tests (user
// 2026-12-14). Judged by the port spec table: nothing lost either way.

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"PortTool/src/knxusb"
	"PortTool/src/ptboard"
	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptplan"
	"PortTool/src/ptreport"
	"PortTool/src/ptseq"
)

// fakeKNX is this PC's KNX interface on a bus shared with the scripted board.
type fakeKNX struct {
	mu     sync.Mutex
	events chan knxusb.Event
	toBoard func(knxusb.Telegram) // the bus: what the PC writes reaches the board
	dropPC  map[byte]bool          // board telegram values the PC does not hear
	sent    []knxusb.Telegram
}

func (k *fakeKNX) Send(t knxusb.Telegram) error {
	k.mu.Lock()
	k.sent = append(k.sent, t)
	k.mu.Unlock()
	k.toBoard(t)
	return nil
}
func (k *fakeKNX) Events() <-chan knxusb.Event { return k.events }
func (k *fakeKNX) Name() string                { return "fake KNX USB" }
func (k *fakeKNX) EMI() string                 { return "cEMI" }
func (k *fakeKNX) Close() error                { return nil }

// tp1 is t as the board reports it: a standard TP1 frame, dotted hex.
func tp1(t knxusb.Telegram) string {
	f := []byte{0xBC, byte(t.Src >> 8), byte(t.Src), byte(t.Dst >> 8), byte(t.Dst), 0x60 | byte(len(t.TPDU)-1)}
	if t.Group {
		f[5] |= 0x80
	}
	f = append(f, t.TPDU...)
	x := byte(0)
	for _, b := range f {
		x ^= b
	}
	f = append(f, ^x)
	h := strings.ToUpper(hex.EncodeToString(f))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ".")
}

type knxBench struct {
	eng   *ptlib.Engine
	board *scriptBoard
	knx   *fakeKNX
}

// newKNXBench wires a scripted board to a fake interface. dropPC: values the
// board writes that the PC misses; dropBoard: values the PC writes that the
// board misses; noIface: the PC has no interface.
func newKNXBench(t *testing.T, dropPC, dropBoard []byte, noIface bool) *knxBench {
	t.Helper()
	k := &fakeKNX{events: make(chan knxusb.Event, 64), dropPC: map[byte]bool{}}
	for _, v := range dropPC {
		k.dropPC[v] = true
	}
	lost := map[string]bool{}
	for _, v := range dropBoard {
		lost[fmt.Sprint(v)] = true
	}
	var fake *scriptBoard
	fake = newScriptBoard(t, func(cmd string, nth int) ([]string, []string) {
		if lines, ok := standardReplies(cmd); ok {
			return lines, nil
		}
		switch {
		case strings.HasPrefix(cmd, "pt.start knx"):
			return []string{"OK knx started"}, nil
		case cmd == "pt.stop knx":
			return []string{"OK knx stopped"}, nil
		case strings.HasPrefix(cmd, "pt.set knx tx="):
			// "tx=31/7/250:3": the board writes onto the bus, the PC hears it.
			var a, b, c, v int
			if _, err := fmt.Sscanf(strings.TrimPrefix(cmd, "pt.set knx tx="), "%d/%d/%d:%d", &a, &b, &c, &v); err == nil && !k.dropPC[byte(v)] {
				k.events <- knxusb.Event{Kind: "ind", T: knxusb.GroupWrite(0x11FA, uint16(a<<11|b<<8|c), byte(v))}
			}
			return []string{"OK knx set"}, nil
		}
		return []string{"ERR unknown " + cmd}, nil
	})
	k.toBoard = func(tg knxusb.Telegram) {
		if !lost[tg.Value()] {
			fake.emit(fmt.Sprintf("!knx.rx t=1 n=9 crc=raw raw=%s", tp1(tg)))
		}
	}
	b := ptboard.New(fake, 0)
	t.Cleanup(func() { b.Close() })
	plan, err := ptplan.Parse([]byte(libPlanJSON))
	if err != nil {
		t.Fatal(err)
	}
	var item ptitems.Item
	for _, it := range ptitems.Catalogue {
		if it.ID == "knx.ext" {
			item = it
		}
	}
	eng := &ptlib.Engine{
		Board: b, Plan: plan, Items: []ptitems.Item{item},
		Runner: func() *ptseq.Runner {
			return &ptseq.Runner{Board: b, OpenPeer: refusePeer, FindCDC: noCDC, Sleep: func(time.Duration) {}}
		},
		KNX: func() (ptlib.KNXPeer, error) {
			if noIface {
				return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyNone}
			}
			return k, nil
		},
	}
	return &knxBench{eng: eng, board: fake, knx: k}
}

func (kb *knxBench) run(t *testing.T, ctx context.Context) ptreport.StepResult {
	t.Helper()
	rep, err := kb.eng.Run(ctx, []ptlib.Pick{{ID: "knx.ext", On: true, Peer: ptitems.PeerPC}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rep.Steps[0]
}

// The judging is the port spec table's: one check per direction, by key.
func specChecks(st ptreport.StepResult) map[string]string {
	out := map[string]string{}
	for _, a := range st.Attempts {
		for _, c := range a.Checks {
			out[c.Check.Spec] = fmt.Sprintf("%s pass=%v", c.Got, c.Pass)
		}
	}
	return out
}

func TestKNXExtBothWaysPasses(t *testing.T) {
	kb := newKNXBench(t, nil, nil, false)
	st := kb.run(t, context.Background())
	if st.Outcome != ptreport.OutcomePass {
		t.Fatalf("outcome %s %q", st.Outcome, st.Reason)
	}
	got := specChecks(st)
	if got["knx.ext.lost_to_pc"] != "0 pass=true" || got["knx.ext.lost_to_board"] != "0 pass=true" {
		t.Errorf("spec checks %v", got)
	}
	if !kb.board.sawCommand("pt.stop knx") {
		t.Error("the session was left running")
	}
	if len(kb.knx.sent) != 5 {
		t.Errorf("the PC wrote %d telegrams, want 5", len(kb.knx.sent))
	}
}

func TestKNXExtLostTelegramFails(t *testing.T) {
	for _, c := range []struct {
		name              string
		dropPC, dropBoard []byte
		key, got          string
	}{
		{"board to PC", []byte{3}, nil, "knx.ext.lost_to_pc", "1 pass=false"},
		{"PC to board", nil, []byte{12, 14}, "knx.ext.lost_to_board", "2 pass=false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := newKNXBench(t, c.dropPC, c.dropBoard, false).run(t, context.Background())
			if st.Outcome != ptreport.OutcomeFail || !strings.HasPrefix(st.Reason, ptlib.ReasonKNXExtShort) {
				t.Fatalf("outcome %s %q, want FAIL %s", st.Outcome, st.Reason, ptlib.ReasonKNXExtShort)
			}
			if got := specChecks(st); got[c.key] != c.got {
				t.Errorf("%s: %q, want %q (all %v)", c.key, got[c.key], c.got, got)
			}
		})
	}
}

// No interface: not run, with the reason; the full test turns that into
// "untick it and run again" (ptpanel/notrun.go).
func TestKNXExtWithoutAnInterfaceIsNotRun(t *testing.T) {
	kb := newKNXBench(t, nil, nil, true)
	st := kb.run(t, context.Background())
	if st.Outcome != ptreport.OutcomeSkipped || !strings.HasPrefix(st.Reason, ptlib.ReasonNoKNXPeer) {
		t.Fatalf("outcome %s %q, want SKIPPED %s", st.Outcome, st.Reason, ptlib.ReasonNoKNXPeer)
	}
	if kb.board.sawCommand("pt.start knx mode=frames ga=none period=500") {
		t.Error("the board was started with no interface to answer it")
	}
}

func TestKNXExtStoppedMidway(t *testing.T) {
	kb := newKNXBench(t, []byte{1, 2, 3, 4, 5}, nil, false) // every board telegram waits its 2 s
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	st := kb.run(t, ctx)
	if st.Outcome != ptreport.OutcomeStopped {
		t.Fatalf("outcome %s %q, want STOPPED", st.Outcome, st.Reason)
	}
	if !kb.board.sawCommand("pt.stop knx") {
		t.Error("the session was left running after the stop")
	}
}
