package ptpanel

// USB companion (USB 陪跑): this PC keeps every aging board's USB port open and
// reads it, throwing the data away, so the boards' USB writes go somewhere
// (decision 202, PORTTOOL-FLOW.md C.3.9 「USB 陪跑页」). Nothing is judged here.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"PortTool/src/ptecho"
	"PortTool/src/serialx"
)

// usbRunScan is how often the ports are listed (C.3.9).
const usbRunScan = 2 * time.Second

// USBRunFile overrides where the on / off state is kept; tests set it.
var USBRunFile string

func usbRunPath() string {
	if USBRunFile != "" {
		return USBRunFile
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "porttool_usbrun.json")
	}
	return "porttool_usbrun.json"
}

// USBRun is the companion reader. List, Open and Skip are seams: Serve gives
// the real ports and the stations' boards, tests give fakes.
type USBRun struct {
	List func() ([]serialx.PortInfo, error)
	Open func(name string) (io.ReadCloser, error)
	// Skip is the USB serials of boards at a production station: their ports
	// belong to the station (C.3.10 「板子的 USB 口」).
	Skip func() map[string]bool
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu    sync.Mutex
	on    bool
	stop  chan struct{}
	done  chan struct{}
	ports map[string]*usbRunPort // by USB serial, else by port name
}

type usbRunPort struct {
	serial, com string
	rc          io.ReadCloser // nil while disconnected
	bytes       int64
	last        time.Time // zero: nothing received yet
	opened      time.Time
}

// usbRunStale is how long without data a row shows red (C.3.9).
const usbRunStale = 10 * time.Second

func (u *USBRun) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

// Resume starts reading when it was on when PortTool last closed.
func (u *USBRun) Resume() {
	var f struct {
		On bool `json:"on"`
	}
	if b, err := os.ReadFile(usbRunPath()); err == nil && json.Unmarshal(b, &f) == nil && f.On {
		u.start()
	}
}

// Set switches it on or off and remembers that for the next start.
func (u *USBRun) Set(on bool) {
	if on {
		u.start()
	} else {
		u.halt()
	}
	b, _ := json.Marshal(map[string]bool{"on": on})
	_ = os.WriteFile(usbRunPath(), append(b, '\n'), 0o644) // a failed write costs only the resume
}

// Close stops reading without changing what is remembered: PortTool is closing.
func (u *USBRun) Close() { u.halt() }

func (u *USBRun) start() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.on {
		return
	}
	u.on, u.stop, u.done = true, make(chan struct{}), make(chan struct{})
	u.ports = map[string]*usbRunPort{}
	go u.loop(u.stop, u.done)
}

func (u *USBRun) halt() {
	u.mu.Lock()
	if !u.on {
		u.mu.Unlock()
		return
	}
	u.on = false
	close(u.stop)
	done := u.done
	u.mu.Unlock()
	<-done
	u.mu.Lock()
	for _, p := range u.ports {
		if p.rc != nil {
			_ = p.rc.Close()
			p.rc = nil
		}
	}
	u.ports = nil
	u.mu.Unlock()
}

func (u *USBRun) loop(stop, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(usbRunScan)
	defer t.Stop()
	for {
		u.scan()
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// scan opens the boards' ports not open yet and closes the ones gone.
func (u *USBRun) scan() {
	list, err := u.List()
	if err != nil {
		return
	}
	var skip map[string]bool
	if u.Skip != nil {
		skip = u.Skip()
	}
	seen := map[string]serialx.PortInfo{}
	for _, p := range list {
		if !p.IsUSB || !strings.EqualFold(p.VID, ptecho.CDCVID) || !strings.EqualFold(p.PID, ptecho.CDCPID) {
			continue
		}
		if p.Serial != "" && skip[strings.ToUpper(p.Serial)] {
			continue
		}
		key := strings.ToUpper(p.Serial)
		if key == "" {
			key = p.Name
		}
		seen[key] = p
	}
	u.mu.Lock()
	if !u.on {
		u.mu.Unlock()
		return
	}
	for key, p := range u.ports {
		if _, ok := seen[key]; !ok && p.rc != nil {
			_ = p.rc.Close() // unplugged, or now at a station
			p.rc = nil
		}
	}
	var want []serialx.PortInfo
	for key, p := range seen {
		if x := u.ports[key]; x == nil || x.rc == nil {
			want = append(want, p)
		}
	}
	u.mu.Unlock()
	for _, p := range want {
		rc, err := u.Open(p.Name)
		key := strings.ToUpper(p.Serial)
		if key == "" {
			key = p.Name
		}
		u.mu.Lock()
		if !u.on {
			u.mu.Unlock()
			if err == nil {
				_ = rc.Close()
			}
			return
		}
		x := u.ports[key]
		if x == nil {
			x = &usbRunPort{serial: p.Serial}
			u.ports[key] = x
		}
		x.com = p.Name
		if err == nil {
			x.rc, x.opened = rc, u.now()
			go u.read(x, rc)
		}
		u.mu.Unlock()
	}
}

// read drains one port until it fails or is closed; the data is dropped.
func (u *USBRun) read(x *usbRunPort, rc io.ReadCloser) {
	buf := make([]byte, 4096)
	for {
		n, err := rc.Read(buf)
		u.mu.Lock()
		if x.rc != rc {
			u.mu.Unlock()
			return // closed by scan or halt
		}
		if n > 0 {
			x.bytes += int64(n)
			x.last = u.now()
		}
		if err != nil {
			_ = rc.Close()
			x.rc = nil // reopened at the next scan if it is still listed
			u.mu.Unlock()
			return
		}
		u.mu.Unlock()
	}
}

// usbRunRow is one board as the page shows it.
type usbRunRow struct {
	Serial  string `json:"serial"`
	COM     string `json:"com"`
	Reading bool   `json:"reading"`
	Bytes   int64  `json:"bytes"`
	IdleMS  int64  `json:"idle_ms"` // since the last data; -1 none yet
	Stale   bool   `json:"stale"`   // nothing for usbRunStale, counted from the opening when nothing came yet
}

func (u *USBRun) view() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	rows := []usbRunRow{}
	now := u.now()
	for _, p := range u.ports {
		idle, from := int64(-1), p.opened
		if !p.last.IsZero() {
			idle = now.Sub(p.last).Milliseconds()
			if p.last.After(from) {
				from = p.last
			}
		}
		rows = append(rows, usbRunRow{Serial: p.serial, COM: p.com, Reading: p.rc != nil, Bytes: p.bytes, IdleMS: idle,
			Stale: p.rc == nil || now.Sub(from) > usbRunStale})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Serial != rows[j].Serial {
			return rows[i].Serial < rows[j].Serial
		}
		return rows[i].COM < rows[j].COM
	})
	return map[string]any{"on": u.on, "ports": rows}
}

// handle is /api/usbrun: GET the state, POST {"on": bool} to switch.
func (u *USBRun) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			On *bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.On == nil {
			writeErr(w, 400, m("go.usbrun.bad_request"))
			return
		}
		u.Set(*req.On)
	}
	writeJSON(w, 200, u.view())
}

// NewUSBRun is the companion on this PC's real ports, skipping the stations' boards.
func NewUSBRun(st *Stations) *USBRun {
	return &USBRun{
		List: serialx.List,
		Open: func(name string) (io.ReadCloser, error) { return serialx.Open(name, 115200) },
		Skip: st.boardSerials,
	}
}

// boardSerials are the USB serials of the boards at the stations: connected,
// or on a tile.
func (st *Stations) boardSerials() map[string]bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := map[string]bool{}
	for _, x := range st.list {
		x.srv.mu.Lock()
		uid := x.srv.uid
		x.srv.mu.Unlock()
		x.line.mu.Lock()
		tuid := x.line.tile.UID
		x.line.mu.Unlock()
		for _, id := range []string{uid, tuid} {
			if s := boardUSBSerial(id); s != "" {
				out[s] = true
			}
		}
	}
	return out
}
