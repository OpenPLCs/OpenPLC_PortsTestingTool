package simboard

// The simulated world (decision 229): a JSON file a test edits the way a person
// works the bench - the board's power, which board it is, the firmware on it,
// the KNX bus's power and noise, and the ST-Links on the USB. The simulated
// board opened as the control port follows it, and the panel's fake ST-Links
// (ptpanel/stflow.go) read their state from it.
//
// TEST ONLY: PORTTOOL_SIM_WORLD is honoured on a test instance; the panel
// clears it on every other start, so no person's PortTool ever reads it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// WorldEnv names the environment variable holding the world file's path.
const WorldEnv = "PORTTOOL_SIM_WORLD"

// FWNone is the board firmware value for a chip with nothing on it.
const FWNone = "none"

// WorldBoard is the simulated board's bench state.
type WorldBoard struct {
	Power    *bool  `json:"power,omitempty"`     // nil means on
	UID      string `json:"uid,omitempty"`       // "" means the built-in 00FACADE...
	FW       string `json:"fw,omitempty"`        // "" the built-in version, FWNone, or a version
	KNXBus   string `json:"knx_bus,omitempty"`   // "ok" (or ""), "dead", "odd"
	KNXNoise int    `json:"knx_noise,omitempty"` // bad KNX frames a second
}

// Powered reports the board's power; unset means on.
func (b WorldBoard) Powered() bool { return b.Power == nil || *b.Power }

// BoardUID is the UID the board answers with.
func (b WorldBoard) BoardUID() string {
	if b.UID == "" {
		return DefaultUID
	}
	return strings.ToUpper(b.UID)
}

// DefaultUID is the simulated board's own UID (sim_main.c).
const DefaultUID = "00FACADE00FACADE00FACADE"

// WorldProbe is one fake ST-Link on the USB.
type WorldProbe struct {
	SN        string   `json:"sn"`
	On        string   `json:"on,omitempty"`      // "board": wired to the simulated board
	Plugged   *bool    `json:"plugged,omitempty"` // nil means plugged in
	UID       string   `json:"uid,omitempty"`     // not on the board: the chip it reads
	Volts     *float64 `json:"volts,omitempty"`   // not on the board: its target voltage
	Class     string   `json:"class,omitempty"`   // not on the board: what its chip carries
	BOR       *int     `json:"bor,omitempty"`
	BORFail   bool     `json:"borfail,omitempty"`
	FlashFail bool     `json:"flash_fail,omitempty"` // flashing through it fails (a probe losing data)
	Hang      bool     `json:"hang,omitempty"`       // the probe does not answer: stuck until "unplugged" (decision 232)
}

// IsPlugged reports whether the probe is on the USB; unset means yes.
func (p WorldProbe) IsPlugged() bool { return p.Plugged == nil || *p.Plugged }

// WorldUSB is another board's own USB port on this PC, seen only by its USB
// serial (decision 264): the 「连着电脑的板子」 list names it from the UIDs the
// panel remembers.
type WorldUSB struct {
	Name   string `json:"name"`   // the port name it shows under, e.g. "COMSIMUSB1"
	Serial string `json:"serial"` // its USB serial number
}

// World is the whole bench.
type World struct {
	Board  WorldBoard   `json:"board"`
	Probes []WorldProbe `json:"probes,omitempty"`
	USB    []WorldUSB   `json:"usb,omitempty"`
}

// WorldPath is the world file, "" when there is none.
func WorldPath() string { return strings.TrimSpace(os.Getenv(WorldEnv)) }

var (
	worldMu   sync.Mutex
	worldLast World
	worldOK   bool
	worldAt   time.Time
	worldSize int64
)

// ReadWorld reads the world file (re-read whenever it changed). A file being
// rewritten that does not parse keeps the last good reading.
func ReadWorld() (World, bool) {
	path := WorldPath()
	if path == "" {
		return World{}, false
	}
	worldMu.Lock()
	defer worldMu.Unlock()
	st, err := os.Stat(path)
	if err != nil {
		return worldLast, worldOK
	}
	if worldOK && st.ModTime().Equal(worldAt) && st.Size() == worldSize {
		return worldLast, true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return worldLast, worldOK
	}
	var w World
	if json.Unmarshal(b, &w) != nil {
		return worldLast, worldOK
	}
	worldLast, worldOK, worldAt, worldSize = w, true, st.ModTime(), st.Size()
	return w, true
}

// UpdateWorld changes the world file in place (PortTool's own act on the
// bench: a fake flash writes the new firmware).
func UpdateWorld(fn func(*World)) error {
	path := WorldPath()
	if path == "" {
		return fmt.Errorf("no simulated world")
	}
	w, _ := ReadWorld()
	fn(&w)
	b, err := json.MarshalIndent(w, "", " ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func knxBusCode(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "dead":
		return 1
	case "odd":
		return 2
	}
	return 0
}

// worldClaimed: the world has one board and its port opens once at a time,
// as a real COM port does; a second open is ErrWorldBusy.
var worldClaimed atomic.Bool

// worldConn is the simulated board as the bench has it: switched on and off,
// swapped, its KNX bus powered or not. The port itself stays open throughout,
// like a USB-serial adapter whose board lost power: writes go nowhere, reads
// wait.
type worldConn struct {
	pr   *io.PipeReader
	pw   *io.PipeWriter
	stop chan struct{}

	mu    sync.Mutex
	cur   *conn  // the running board, nil while off
	on    bool   // what was last applied
	key   string // the uid / firmware it was started with
	knx   int
	noise int
	shut  bool
}

// ErrWorldBusy is a second open of the simulated board's port while one is
// open: refused like a COM port already in use, so nothing ever talks to a
// second, always-on board behind the world's back.
var ErrWorldBusy = errors.New("the simulated board's port is already open (like a COM port in use)")

func openWorld() (*worldConn, bool, error) {
	if WorldPath() == "" {
		return nil, false, nil
	}
	if !worldClaimed.CompareAndSwap(false, true) {
		return nil, true, ErrWorldBusy
	}
	if _, err := Find(); err != nil {
		worldClaimed.Store(false)
		return nil, true, err
	}
	pr, pw := io.Pipe()
	w := &worldConn{pr: pr, pw: pw, stop: make(chan struct{})}
	w.apply()
	go w.watch()
	return w, true, nil
}

func (w *worldConn) watch() {
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-t.C:
			w.apply()
		}
	}
}

// apply brings the board in line with the world file.
func (w *worldConn) apply() {
	wd, _ := ReadWorld()
	b := wd.Board
	want := b.Powered() && b.FW != FWNone
	key := b.BoardUID() + "|" + b.FW
	knx, noise := knxBusCode(b.KNXBus), b.KNXNoise

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.shut {
		return
	}
	// Power gone, or another board / firmware: the running one stops dead.
	if w.cur != nil && (!want || key != w.key) {
		w.kill()
	}
	// Power back (or a new board): it boots afresh. A board that died by
	// itself stays dead until the next power cycle, as a real one would.
	if want && w.cur == nil && (!w.on || key != w.key) {
		env := append(os.Environ(),
			"SIM_UID="+b.BoardUID(),
			"SIM_KNX_BUS="+strconv.Itoa(knx),
			"SIM_KNX_NOISE="+strconv.Itoa(noise))
		if b.FW != "" {
			env = append(env, "SIM_VERSION="+b.FW)
		}
		if c, err := startSim(env); err == nil {
			w.cur, w.key, w.knx, w.noise = c, key, knx, noise
			go func(c *conn) { _, _ = io.Copy(w.pw, c.out) }(c)
		}
	}
	w.on = want
	w.key = key
	// The KNX bus has its own supply: switched without rebooting the board.
	if w.cur != nil {
		if knx != w.knx {
			_, _ = io.WriteString(w.cur.in, fmt.Sprintf("sim.knxbus %d\n", knx))
			w.knx = knx
		}
		if noise != w.noise {
			_, _ = io.WriteString(w.cur.in, fmt.Sprintf("sim.knxnoise %d\n", noise))
			w.noise = noise
		}
	}
}

// kill cuts the running board's power: no goodbye, no last frames.
func (w *worldConn) kill() {
	c := w.cur
	w.cur = nil
	if c == nil {
		return
	}
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.in.Close()
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
	}
}

func (w *worldConn) Read(p []byte) (int, error) { return w.pr.Read(p) }

func (w *worldConn) Write(p []byte) (int, error) {
	w.mu.Lock()
	c := w.cur
	w.mu.Unlock()
	if c != nil {
		_, _ = c.in.Write(p)
	}
	return len(p), nil
}

func (w *worldConn) Close() error {
	w.mu.Lock()
	if w.shut {
		w.mu.Unlock()
		return nil
	}
	w.shut = true
	close(w.stop)
	w.kill()
	w.mu.Unlock()
	_ = w.pw.Close()
	worldClaimed.Store(false)
	return nil
}
