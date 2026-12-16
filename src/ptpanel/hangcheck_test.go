package ptpanel

import (
	"sync/atomic"
	"testing"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/stlinkusb"
)

// A control port silent for more than hangAfter makes the registered ST-Link
// look at the core (decision 262); the connection zone gets one word.
func TestSilentControlPortAsksTheSTLink(t *testing.T) {
	old := readCore
	t.Cleanup(func() { readCore = old })
	var calls atomic.Int32
	readCore = func(sn string) (stlinkusb.CoreState, error) {
		calls.Add(1)
		return stlinkusb.CoreState{SN: sn, Powered: true, Vect: 3, FaultPC: 0x0804BEEF, FaultKind: 1}, nil
	}
	s := New()
	b := ptboard.New(newFakePort(), 0)
	t.Cleanup(func() { _ = b.Close() })
	s.mu.Lock()
	s.board, s.portNam, s.STLinkSN = b, "COM9", "SNREAL"
	s.mu.Unlock()

	// Answering: nothing is asked.
	s.conn.mu.Lock()
	s.conn.answered, s.conn.answeredBoard = time.Now(), b
	s.conn.mu.Unlock()
	s.maybeCheckHang()
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("the ST-Link was asked while the board answers")
	}

	s.conn.mu.Lock()
	s.conn.answered = time.Now().Add(-8 * time.Second)
	s.conn.mu.Unlock()
	s.maybeCheckHang()
	var h map[string]any
	for i := 0; i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
		if h, _ = s.connJSON()["hang"].(map[string]any); h != nil && h["word"] != "checking" {
			break
		}
	}
	if h == nil || h["word"] != "fault" || h["fault"] != "HardFault" || h["pc"] != "0x0804BEEF" {
		t.Fatalf("hang = %v", h)
	}
	// Not asked again on every poll.
	s.maybeCheckHang()
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Errorf("asked %d times, want 1 within hangEvery", n)
	}
	// The board answers again: the word goes.
	s.conn.mu.Lock()
	s.conn.answered = time.Now()
	s.conn.mu.Unlock()
	if s.connJSON()["hang"] != nil {
		t.Error("the word stays after the board answered")
	}
}

// The simulated board without a probe is never looked at.
func TestHangCheckSkipsTheSimulatedBoard(t *testing.T) {
	old := readCore
	t.Cleanup(func() { readCore = old })
	readCore = func(sn string) (stlinkusb.CoreState, error) {
		t.Error("the ST-Link was asked for the simulated board")
		return stlinkusb.CoreState{}, nil
	}
	s := New()
	b := ptboard.New(newFakePort(), 0)
	t.Cleanup(func() { _ = b.Close() })
	s.mu.Lock()
	s.board, s.portNam, s.STLinkSN = b, "sim", "SNREAL"
	s.mu.Unlock()
	s.conn.mu.Lock()
	s.conn.answered, s.conn.answeredBoard = time.Now().Add(-time.Minute), b
	s.conn.mu.Unlock()
	s.maybeCheckHang()
	time.Sleep(50 * time.Millisecond)
}
