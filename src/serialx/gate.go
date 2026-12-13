package serialx

// One PortTool shares a port between a background look and a person.
//
// The fixture line asks the registered control port for pt.id every second
// (line.go probeID) and, while nothing answers - a board that is just being
// flashed or is still booting - holds it for the whole 1.5 s wait. A Windows
// COM port opens once at a time, so 重新检测, 「自动找」 or a connect pressed in
// that window failed with "in use", and some USB serial drivers (the PL2303 on
// the bench) still say "in use" for ~100 ms after the port was closed. Seen on
// COM3 on 2026-12-12: right after a flash the RS232 port would not open from
// the panel, then did a while later.
//
// The gate settles it inside the process:
//   - a background look checks Wanted first and skips the round when this
//     process already holds the port or someone here waits for it, so it never
//     takes a port from a person and never reports our own hold as "in use";
//     once open it marks itself with AsBrief;
//   - Open waits for a brief hold to end (at most OpenWait) instead of
//     failing, and retries an "in use" that comes right after a hold of ours
//     ended (the driver's release lag);
//   - a port held for good by this process (the panel's board connection)
//     still fails at once, as before: waiting would only delay the same answer.

import (
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

// OpenWait bounds how long Open waits for a brief hold of this process to end:
// longer than the 1.5 s pt.id look plus the driver's release lag.
var OpenWait = 3 * time.Second

// releaseLag is how long after one of our holds ended an "in use" from the OS
// is taken for the driver's lag and retried, not for another program.
var releaseLag = 500 * time.Millisecond

type gateState struct {
	mu       sync.Mutex
	changed  chan struct{} // closed and replaced on every change
	brief    map[string]int
	held     map[string]int
	waiting  map[string]int
	lastFree map[string]time.Time
	lastOpen map[string]time.Time
}

var gate = gateState{
	changed:  make(chan struct{}),
	brief:    map[string]int{},
	held:     map[string]int{},
	waiting:  map[string]int{},
	lastFree: map[string]time.Time{},
	lastOpen: map[string]time.Time{},
}

// gateKey is the port's name as the OS compares it: COM3 and com3 are one port
// on Windows.
func gateKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// notify wakes every waiter; gate.mu is held.
func (g *gateState) notify() {
	close(g.changed)
	g.changed = make(chan struct{})
}

// AsBrief marks a port just opened through Open as a short background look
// (open, ask, close): from now until it is closed, Open from elsewhere in this
// process waits for it instead of failing. A port that did not come from Open
// (the simulated board, a test's fake) is left as it is.
func AsBrief(rw io.ReadWriteCloser) {
	p, ok := rw.(*gatedPort)
	if !ok {
		return
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if p.brief || p.closed {
		return
	}
	p.brief = true
	gate.held[p.key]--
	gate.brief[p.key]++
	gate.notify()
}

// Wanted says whether this process holds name, looks at it, or waits for it:
// a background look checks it first and skips the round when it is true.
func Wanted(name string) bool {
	k := gateKey(name)
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.held[k] > 0 || gate.brief[k] > 0 || gate.waiting[k] > 0
}

// gatedOpen runs open under the gate: it waits out brief holds, retries the
// release lag, and counts the port as held until the returned port is closed.
func gatedOpen(name string, open func() (serial.Port, error)) (serial.Port, error) {
	k := gateKey(name)
	deadline := time.Now().Add(OpenWait)
	gate.mu.Lock()
	gate.waiting[k]++
	defer func() {
		gate.mu.Lock()
		gate.waiting[k]--
		gate.notify()
		gate.mu.Unlock()
	}()
	for {
		// A brief look of ours holds it: wait for it to end.
		for gate.brief[k] > 0 && time.Now().Before(deadline) {
			ch := gate.changed
			gate.mu.Unlock()
			select {
			case <-ch:
			case <-time.After(time.Until(deadline)):
			}
			gate.mu.Lock()
		}
		gate.mu.Unlock()
		p, err := open()
		gate.mu.Lock()
		if err == nil {
			gate.held[k]++
			gate.lastOpen[k] = time.Now()
			gate.mu.Unlock()
			return &gatedPort{Port: p, key: k}, nil
		}
		// Ours: a look holds it, one ended a moment ago, or one has just opened
		// it and not yet marked itself brief.
		lag := gate.brief[k] > 0 || time.Since(gate.lastFree[k]) < releaseLag ||
			(gate.held[k] > 0 && time.Since(gate.lastOpen[k]) < releaseLag)
		if ClassifyOpen(err) != OpenInUse || !lag || !time.Now().Add(50*time.Millisecond).Before(deadline) {
			gate.mu.Unlock()
			return nil, err
		}
		// Ours a moment ago (or ours right now): the driver has not let go yet.
		gate.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		gate.mu.Lock()
	}
}

// gatedPort is a port opened through the gate; Close gives it back.
// brief and closed are guarded by gate.mu.
type gatedPort struct {
	serial.Port
	key    string
	brief  bool
	closed bool
}

func (p *gatedPort) Close() error {
	err := p.Port.Close()
	gate.mu.Lock()
	if !p.closed {
		p.closed = true
		if p.brief {
			gate.brief[p.key]--
		} else {
			gate.held[p.key]--
		}
		gate.lastFree[p.key] = time.Now()
		gate.notify()
	}
	gate.mu.Unlock()
	return err
}
