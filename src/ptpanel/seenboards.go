package ptpanel

// 「连着电脑的板子」 in the R&D wiring column (decision 264, PORTTOOL-FLOW.md
// C.3.6 「左 · 接线」): every real board this PC sees, one row each, named by
// its UID - from pt.id on the control port, from the chip through an ST-Link,
// or, for a board seen only on USB, from the remembered UIDs whose USB serial
// is the port's (boardmem.go).

import (
	"sort"
	"strings"
	"time"

	"PortTool/src/ptecho"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/stlink"
)

// seenRow is one board of the list.
type seenRow struct {
	UID        string   `json:"uid,omitempty"`        // the board's UID, "" when unknown or ambiguous
	Maybe      []string `json:"maybe,omitempty"`      // USB only: two or more remembered UIDs share its serial
	Remembered bool     `json:"remembered,omitempty"` // USB only: UID found from the memory by its serial
	Ctl        string   `json:"ctl,omitempty"`        // the control port it answers pt.id on
	SN         string   `json:"sn,omitempty"`         // the ST-Link it is wired to
	USB        string   `json:"usb,omitempty"`        // its own USB port
	Serial     string   `json:"serial,omitempty"`     // that port's USB serial
}

// seenInput is what the list is made from.
type seenInput struct {
	CtlPort string // the control port, "" when none is connected
	CtlUID  string // the board on it
	CtlSim  bool   // it is the simulated board: not listed, its UID still merges
	RefUID  string // the reference board: its USB port is not another board
	Probes  []stlink.Probe
	Ports   []serialx.PortInfo
	// Remembered lists the remembered UIDs with this USB serial.
	Remembered func(serial string) []string
}

// isBoardCDC says a port is a board's own USB (ST's virtual COM port, decision 163).
func isBoardCDC(p serialx.PortInfo) bool {
	return strings.EqualFold(p.VID, ptecho.CDCVID) && strings.EqualFold(p.PID, ptecho.CDCPID) && p.Serial != ""
}

// seenBoards builds the list: the control-port board first, then the boards
// behind ST-Links, then boards seen only on USB. One board is one row: a probe
// on the control-port board and a board's own USB port join its row.
func seenBoards(in seenInput) []seenRow {
	rows := []seenRow{}
	ctlUID := strings.ToUpper(in.CtlUID)
	find := func(uid string) int {
		for i, r := range rows {
			if r.UID != "" && strings.EqualFold(r.UID, uid) {
				return i
			}
		}
		return -1
	}
	if in.CtlPort != "" && ctlUID != "" && !in.CtlSim {
		rows = append(rows, seenRow{UID: ctlUID, Ctl: in.CtlPort})
	}
	probes := append([]stlink.Probe(nil), in.Probes...)
	sort.Slice(probes, func(i, j int) bool { return probes[i].SN < probes[j].SN })
	for _, p := range probes {
		t := strings.ToUpper(p.Target)
		if boardUSBSerial(t) == "" {
			continue // no board read behind it
		}
		if i := find(t); i >= 0 {
			if rows[i].SN == "" {
				rows[i].SN = p.SN
			}
			continue
		}
		if t == simboard.DefaultUID || (in.CtlSim && t == ctlUID) {
			continue // the simulated board behind a test ST-Link
		}
		rows = append(rows, seenRow{UID: t, SN: p.SN})
	}
	refSerial := boardUSBSerial(in.RefUID)
	simSerial := ""
	if in.CtlSim {
		simSerial = boardUSBSerial(ctlUID)
	}
	ports := append([]serialx.PortInfo(nil), in.Ports...)
	sort.Slice(ports, func(i, j int) bool { return ports[i].Name < ports[j].Name })
	for _, p := range ports {
		if !isBoardCDC(p) || (refSerial != "" && strings.EqualFold(p.Serial, refSerial)) ||
			(simSerial != "" && strings.EqualFold(p.Serial, simSerial)) {
			continue
		}
		joined := false
		for i := range rows {
			if rows[i].UID != "" && rows[i].USB == "" && strings.EqualFold(boardUSBSerial(rows[i].UID), p.Serial) {
				rows[i].USB, rows[i].Serial, joined = p.Name, strings.ToUpper(p.Serial), true
				break
			}
		}
		if joined {
			continue
		}
		r := seenRow{USB: p.Name, Serial: strings.ToUpper(p.Serial)}
		var cands []string
		if in.Remembered != nil {
			cands = in.Remembered(p.Serial)
		}
		switch {
		case len(cands) == 1:
			r.UID, r.Remembered = cands[0], true
		case len(cands) > 1:
			r.Maybe = cands
		}
		rows = append(rows, r)
	}
	return rows
}

// seenPortsEvery: the serial port list behind the USB rows is read at most
// this often (the page polls /api/conn once a second).
const seenPortsEvery = 3 * time.Second

var seenPortCache struct {
	at    time.Time
	ports []serialx.PortInfo
}

// seenPorts is the PC's serial ports, plus the simulated world's USB boards on
// a test instance (simboard.World.USB; the world is honoured only there).
func seenPorts() []serialx.PortInfo {
	boardMem.mu.Lock() // the cache shares the memory's lock; both are tiny
	if time.Since(seenPortCache.at) < seenPortsEvery && seenPortCache.ports != nil {
		ps := seenPortCache.ports
		boardMem.mu.Unlock()
		return withWorldUSB(ps)
	}
	boardMem.mu.Unlock()
	ps, _ := serialx.List()
	if ps == nil {
		ps = []serialx.PortInfo{}
	}
	boardMem.mu.Lock()
	seenPortCache.at, seenPortCache.ports = time.Now(), ps
	boardMem.mu.Unlock()
	return withWorldUSB(ps)
}

func withWorldUSB(ps []serialx.PortInfo) []serialx.PortInfo {
	w, ok := simboard.ReadWorld()
	if !ok || len(w.USB) == 0 {
		return ps
	}
	out := append([]serialx.PortInfo(nil), ps...)
	for _, u := range w.USB {
		out = append(out, serialx.PortInfo{Name: u.Name, VID: ptecho.CDCVID, PID: ptecho.CDCPID, Serial: u.Serial, IsUSB: true})
	}
	return out
}

// seenJSON is the list for GET /api/conn, from the state the poll already has.
func (s *Server) seenJSON() []seenRow {
	board, ref := s.connUIDs()
	s.mu.Lock()
	port, connected := s.portNam, s.board != nil
	s.mu.Unlock()
	s.conn.mu.Lock()
	probes := append([]stlink.Probe(nil), s.conn.probe.probes...)
	s.conn.mu.Unlock()
	if !connected {
		port, board = "", ""
	}
	return seenBoards(seenInput{
		CtlPort: port, CtlUID: board, CtlSim: simboard.IsSim(port), RefUID: ref,
		Probes: probes, Ports: seenPorts(), Remembered: rememberedFor,
	})
}
