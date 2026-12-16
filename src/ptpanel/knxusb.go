package ptpanel

// The connection block's KNX interface row and the KNX window's PC end
// (decisions 151 #8, 221; PORTTOOL-FLOW.md C.3.6 "连接区", C.3.7 "上位机 KNX"):
// KNX USB interfaces and KNXnet/IP interfaces on the local networks, one of
// them picked, as ETS picks its interface.

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"PortTool/src/knxip"
	"PortTool/src/knxusb"
	"PortTool/src/ptlib"
	"PortTool/src/simboard"
)

// knxIface is one interface the PC could use. ID is "usb:<HID path>" or
// "ip:<ip:port>"; it is what porttool_settings.json remembers.
type knxIface struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // usb | ip
	Label  string `json:"label"`
	Secure bool   `json:"secure,omitempty"` // ip: tunnelling needs KNX IP Secure
	Tunnel bool   `json:"tunnel"`           // ip: offers tunnelling; usb: always
	usb    knxusb.DeviceInfo
	ip     knxip.Device
}

// knxState is the row: what was found last, and which one was picked.
type knxState struct {
	scanned     bool
	scanning    bool
	unsupported bool // no KNX USB on this system; IP still works
	ifaces      []knxIface
	pick        string
	err         string
	// missing is the remembered interface when this search did not find it
	// (decision 235): nothing else is picked in its place.
	missing string
	// lastScan is when the last search ended (decision 250).
	lastScan time.Time
}

// knxAutoGap: a page opened within this of the last search does not search again.
const knxAutoGap = time.Minute

// knxPeerRescan: the KNX window starting with no usable interface searches
// again when the last search is older than this.
const knxPeerRescan = 10 * time.Second

// knxScan looks for interfaces again in the background (decision 240): the
// USB ones at once, each KNXnet/IP one the moment it answers - the list grows
// while the search runs (the page polls while scanning), and the ones found
// last time stay listed until the search is over. The pick is kept when still
// there, else the remembered one is taken as soon as it shows; a remembered
// one that never answers is said, not swapped (decision 235); with nothing
// remembered the only one found is taken.
func (c *connState) knxScan() {
	if c.knxBegin() {
		c.knxRun()
	}
}

// knxBegin marks a search as running; false when one already is.
func (c *connState) knxBegin() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.knx.scanning {
		return false
	}
	c.knx.scanning = true
	return true
}

// knxRun is the search knxBegin started.
func (c *connState) knxRun() {
	c.mu.Lock()
	old := c.knx.ifaces
	c.mu.Unlock()

	saved := loadSettings().KNXIface
	usb, err := knxusb.List()
	unsupported := errors.Is(err, knxusb.ErrUnsupported)
	errText := ""
	if err != nil && !unsupported {
		errText = err.Error()
	}
	var fresh []knxIface
	for _, d := range usb {
		fresh = append(fresh, knxIface{ID: "usb:" + d.Path, Kind: "usb", Label: d.Label() + " · USB", Tunnel: true, usb: d})
	}
	// merged: this search's finds, then last time's not yet seen again.
	merged := func() []knxIface {
		out := append([]knxIface(nil), fresh...)
		for _, o := range old {
			dup := false
			for _, f := range fresh {
				dup = dup || f.ID == o.ID
			}
			if !dup && o.Kind == "ip" {
				out = append(out, o)
			}
		}
		return out
	}
	has := func(list []knxIface, id string) bool {
		for _, x := range list {
			if x.ID == id {
				return true
			}
		}
		return false
	}
	publish := func() {
		c.knx.ifaces, c.knx.unsupported = merged(), unsupported
		if c.knx.pick == "" && saved != "" && has(fresh, saved) {
			c.knx.pick, c.knx.missing = saved, ""
		}
	}
	c.mu.Lock()
	c.knx.err = errText
	publish()
	c.mu.Unlock()

	// Asked directly besides the multicast search: the remembered one and
	// every KNXnet/IP interface seen or added before (decision 248).
	var extra []string
	for _, id := range append([]string{saved}, loadSettings().KNXKnown...) {
		if a := strings.TrimPrefix(id, "ip:"); strings.HasPrefix(id, "ip:") && !slices.Contains(extra, a) {
			extra = append(extra, a)
		}
	}
	ipErr := knxip.DiscoverEach(extra, func(d knxip.Device) {
		f := knxIface{ID: "ip:" + d.Addr, Kind: "ip", Label: d.Label(), Secure: d.Secure, Tunnel: d.Tunnel, ip: d}
		knxRemember(f.ID)
		c.mu.Lock()
		defer c.mu.Unlock()
		if !has(fresh, f.ID) {
			fresh = append(fresh, f)
		}
		publish()
	})

	c.mu.Lock()
	defer c.mu.Unlock()
	c.knx.scanning, c.knx.scanned, c.knx.lastScan = false, true, time.Now()
	c.knx.ifaces, c.knx.unsupported = fresh, unsupported
	if ipErr != nil && errText == "" {
		c.knx.err = ipErr.Error()
	}
	c.knx.missing = ""
	switch {
	case c.knx.pick != "" && has(fresh, c.knx.pick):
	case has(fresh, saved):
		c.knx.pick = saved
	case saved != "":
		c.knx.pick, c.knx.missing = "", saved
	case len(fresh) == 1:
		c.knx.pick = fresh[0].ID
	default:
		c.knx.pick = ""
	}
}

func (c *connState) knxJSONLocked() map[string]any {
	ifaces := c.knx.ifaces
	if ifaces == nil {
		ifaces = []knxIface{}
	}
	return map[string]any{"unsupported": c.knx.unsupported, "ifaces": ifaces, "pick": c.knx.pick,
		"error": c.knx.err, "scanning": c.knx.scanning || !c.knx.scanned, "missing": c.knx.missing}
}

// handleKNXUSB: GET reports the row (searching once, in the background),
// POST {"rescan": true} starts a new search and answers at once, POST {"pick": id}
// picks one and remembers it.
func (s *Server) handleKNXUSB(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Rescan bool `json:"rescan"`
		// Auto: the page's own check on opening (decision 250): no new search
		// within knxAutoGap of the last one - a gateway asked too often goes quiet.
		Auto bool    `json:"auto"`
		Pick *string `json:"pick"`
		// Add is a KNXnet/IP interface typed by its IP (decision 248): kept and searched for.
		Add string `json:"add"`
	}
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	c := &s.conn
	c.mu.Lock()
	first := !c.knx.scanned && !c.knx.scanning
	c.mu.Unlock()
	// The search runs in the background and the list grows as interfaces
	// answer (decision 240): a rescan answers at once with scanning set.
	if a := strings.TrimSpace(body.Add); a != "" {
		if !strings.Contains(a, ":") {
			a += ":3671"
		}
		if net.ParseIP(strings.Split(a, ":")[0]) == nil {
			writeErr(w, 400, m("knxwin.iface.add_bad"))
			return
		}
		knxRemember("ip:" + a)
		body.Rescan = true
	}
	if body.Rescan && body.Auto && !first {
		c.mu.Lock()
		recent := time.Since(c.knx.lastScan) < knxAutoGap
		c.mu.Unlock()
		if recent {
			body.Rescan = false
		}
	}
	// The simulated board has no KNX bus (knxPeer): no search by itself; an
	// asked-for one (再查, a pick in the registration) still runs.
	sim := s.simBoard.Load()
	if (body.Rescan || (first && !sim)) && c.knxBegin() {
		go c.knxRun()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if body.Pick != nil {
		c.knx.pick = ""
		if *body.Pick == "" {
			// 无: nothing remembered any more.
			st := loadSettings()
			st.KNXIface = ""
			_ = saveSettings(st)
			c.knx.missing = ""
		}
		for _, d := range c.knx.ifaces {
			if d.ID == *body.Pick {
				c.knx.pick = d.ID
				st := loadSettings()
				st.KNXIface = d.ID
				_ = saveSettings(st)
				c.knx.missing = ""
			}
		}
	}
	out := c.knxJSONLocked()
	if sim {
		out["sim"] = true
		out["scanning"] = c.knx.scanning
	}
	writeJSON(w, 200, out)
}

// knxPeer opens the picked interface for the KNX window. The simulated board
// has no KNX bus to share, so it gets none (C.3.7 "KNX 分析窗口").
func (s *Server) knxPeer(port string) func() (ptlib.KNXPeer, error) {
	return func() (ptlib.KNXPeer, error) {
		if simboard.IsSim(port) {
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhySim}
		}
		c := &s.conn
		c.mu.Lock()
		scanned := c.knx.scanned
		c.mu.Unlock()
		if !scanned {
			c.knxScan()
		}
		// A search still running (the page started it): wait for the picked
		// interface to answer, or for the search to end (decision 240).
		for i := 0; i < 80; i++ {
			c.mu.Lock()
			wait := c.knx.scanning && (c.knx.pick == "" || !knxHas(c.knx.ifaces, c.knx.pick))
			c.mu.Unlock()
			if !wait {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		c.mu.Lock()
		st := c.knx
		c.mu.Unlock()
		var it *knxIface
		for i := range st.ifaces {
			if st.ifaces[i].ID == st.pick {
				it = &st.ifaces[i]
			}
		}
		// Nothing usable from a search that is a while old: a KNX IP interface
		// still booting when the bus got power answers later (user 2026-12-16).
		// Search again in the background; the window opens its PC end when the
		// pick shows up (knxFollowIface in knxwin.js), the board's half does not wait.
		if it == nil && !st.scanning && time.Since(st.lastScan) > knxPeerRescan {
			go c.knxScan()
		}
		switch {
		case len(st.ifaces) == 0:
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyNone, Detail: st.err}
		case it == nil:
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyPick}
		case it.Kind == "ip" && it.Secure:
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhySecure, Detail: it.Label}
		case it.Kind == "ip":
			t, err := knxip.Dial(it.ip.Addr, it.ip.Name)
			var ce knxip.ConnectError
			if errors.As(err, &ce) && ce.Busy() {
				return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyBusy, Detail: it.Label}
			}
			if err != nil {
				return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyOpen, Detail: err.Error()}
			}
			return t, nil
		}
		dev, err := knxusb.OpenHID(it.usb.Path)
		if err != nil {
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyOpen, Detail: err.Error()}
		}
		k, err := knxusb.Open(dev, it.usb.Label())
		if err != nil {
			return nil, ptlib.KNXUnavailable{Why: ptlib.KNXWhyOpen, Detail: err.Error()}
		}
		return k, nil
	}
}

func knxHas(list []knxIface, id string) bool {
	for _, x := range list {
		if x.ID == id {
			return true
		}
	}
	return false
}

// knxRemember keeps a KNXnet/IP interface among the known ones (decision 248).
func knxRemember(id string) {
	if !strings.HasPrefix(id, "ip:") {
		return
	}
	st := loadSettings()
	if slices.Contains(st.KNXKnown, id) {
		return
	}
	st.KNXKnown = append(st.KNXKnown, id)
	_ = saveSettings(st)
}

// knxReady says this PC has a KNX interface picked and found, for the big
// screen's wiring check (user 2026-12-14).
func (s *Server) knxReady() bool {
	c := &s.conn
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.knx.pick != "" && knxHas(c.knx.ifaces, c.knx.pick)
}
