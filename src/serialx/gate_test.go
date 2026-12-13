package serialx

import (
	"errors"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"
)

// fakeOS is an OS whose ports open once at a time, like a Windows COM port,
// and that keeps a port "in use" for lag after it was closed, like the PL2303
// driver (the COM3 incident 2026-12-12). otherProgram holds ports outside this
// process.
type fakeOS struct {
	mu           sync.Mutex
	open         map[string]bool
	freeAt       map[string]time.Time
	lag          time.Duration
	otherProgram map[string]bool
}

type fakeOSPort struct {
	serial.Port // nil: the gate only calls Close
	os          *fakeOS
	name        string
}

func (p *fakeOSPort) Close() error {
	p.os.mu.Lock()
	defer p.os.mu.Unlock()
	delete(p.os.open, p.name)
	p.os.freeAt[p.name] = time.Now().Add(p.os.lag)
	return nil
}

func (f *fakeOS) openPort(name string, _ int) (serial.Port, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.open[name] || f.otherProgram[name] || time.Now().Before(f.freeAt[name]) {
		return nil, ErrPortInUse
	}
	f.open[name] = true
	return &fakeOSPort{os: f, name: name}, nil
}

func withFakeOS(t *testing.T, lag time.Duration) *fakeOS {
	t.Helper()
	f := &fakeOS{open: map[string]bool{}, freeAt: map[string]time.Time{}, lag: lag, otherProgram: map[string]bool{}}
	saved, savedWait := rawOpen, OpenWait
	rawOpen = f.openPort
	OpenWait = 3 * time.Second
	t.Cleanup(func() { rawOpen, OpenWait = saved, savedWait })
	return f
}

// look is what the fixture line's probeID does: skip when wanted, else open,
// mark brief, hold for d, close.
func look(name string, d time.Duration) (skipped bool, err error) {
	if Wanted(name) {
		return true, nil
	}
	p, err := Open(name, DefaultBaud)
	if err != nil {
		return false, err
	}
	AsBrief(p)
	time.Sleep(d)
	return false, p.Close()
}

// A person's open during the 1.5 s pt.id look waits for it and gets the port,
// even with the driver's release lag after the look closes.
func TestOpenWaitsForABriefLook(t *testing.T) {
	withFakeOS(t, 100*time.Millisecond)
	done := make(chan error, 1)
	go func() { _, err := look("COM3", 600*time.Millisecond); done <- err }()
	time.Sleep(50 * time.Millisecond) // the look is holding the port now

	start := time.Now()
	p, err := Open("com3", DefaultBaud) // Windows names compare without case
	if err != nil {
		t.Fatalf("open during a look failed: %v", err)
	}
	defer p.Close()
	if took := time.Since(start); took < 400*time.Millisecond {
		t.Errorf("opened after %v, before the look let go", took)
	}
	if err := <-done; err != nil {
		t.Fatalf("the look: %v", err)
	}
}

// Right after a look closed, the driver still says "in use" for a moment:
// Open retries that instead of failing.
func TestOpenRetriesTheReleaseLag(t *testing.T) {
	withFakeOS(t, 150*time.Millisecond)
	if _, err := look("COM3", 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	p, err := Open("COM3", DefaultBaud)
	if err != nil {
		t.Fatalf("open right after a look: %v", err)
	}
	p.Close()
}

// While someone in this process holds or waits for the port, the background
// look skips its round: it neither takes the port nor reports our own hold
// as "in use".
func TestLookYieldsToAHolderAndAWaiter(t *testing.T) {
	f := withFakeOS(t, 0)
	held, err := Open("COM3", DefaultBaud)
	if err != nil {
		t.Fatal(err)
	}
	if skipped, err := look("COM3", 0); !skipped || err != nil {
		t.Errorf("look while the panel holds COM3: skipped=%v err=%v, want a skip", skipped, err)
	}
	held.Close()

	// A waiter: a look holds the port, a person waits, a second look comes.
	go look("COM3", 400*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	got := make(chan error, 1)
	go func() {
		p, err := Open("COM3", DefaultBaud)
		if err == nil {
			p.Close()
		}
		got <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if !Wanted("COM3") {
		t.Error("a waiting open is not seen as wanted")
	}
	if skipped, _ := look("COM3", 0); !skipped {
		t.Error("a second look jumped ahead of the waiting person")
	}
	if err := <-got; err != nil {
		t.Errorf("the waiting open: %v", err)
	}
	_ = f
}

// A port held for good by this process (the panel's board connection) or by
// another program still fails at once: waiting would only delay the answer.
func TestOpenFailsAtOnceOnALongHold(t *testing.T) {
	f := withFakeOS(t, 0)
	held, err := Open("COM3", DefaultBaud)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	time.Sleep(releaseLag + 50*time.Millisecond) // well past its open
	start := time.Now()
	if _, err := Open("COM3", DefaultBaud); !errors.Is(err, ErrPortInUse) {
		t.Errorf("second open of a held port: %v, want in use", err)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("failing on a long hold took %v", took)
	}

	f.otherProgram["COM9"] = true
	start = time.Now()
	if _, err := Open("COM9", DefaultBaud); ClassifyOpen(err) != OpenInUse {
		t.Errorf("port of another program: %v, want in use", err)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Errorf("failing on another program's port took %v", took)
	}
	if Wanted("COM9") {
		t.Error("a failed open left COM9 counted as wanted")
	}
}
