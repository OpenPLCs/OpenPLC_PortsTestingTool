package ptpanel

// A board swapped behind the same control port (decision 223): the RS232
// adapter stays open and the new board answers rtc.read like the old one, so
// the UID and firmware the page showed were the old board's (user 2026-12-09:
// 「固件版本号也不对，这块板子不是 0.18.19」). While nothing runs, the control
// port is asked pt.id every reidEvery; a different UID or firmware re-reads the
// board's description and starts over with the converters.

import (
	"strings"
	"time"

	"PortTool/src/ptboard"
	"PortTool/src/ptproto"
)

const reidEvery = 3 * time.Second

type reidState struct {
	board  *ptboard.Board
	at     time.Time
	asking bool
}

// libIdle: no R&D run, card session or whole-board run is going. pt.id pauses
// an unfinished aging on the board (C.3.9), so it is never asked during one.
func (s *Server) libIdle() bool {
	s.lib.mu.Lock()
	defer s.lib.mu.Unlock()
	return len(s.lib.runs) == 0
}

// recheckBoard runs from the connection poll; the ask itself is in the background.
func (s *Server) recheckBoard() {
	s.mu.Lock()
	b := s.board
	s.mu.Unlock()
	if b == nil {
		return
	}
	c := &s.conn
	c.mu.Lock()
	if c.reid.asking || (c.reid.board == b && time.Since(c.reid.at) < reidEvery) {
		c.mu.Unlock()
		return
	}
	c.reid = reidState{board: b, at: time.Now(), asking: true}
	c.mu.Unlock()
	go func() {
		defer func() {
			c.mu.Lock()
			c.reid.asking = false
			c.mu.Unlock()
		}()
		if s.libIdle() {
			s.reidentify(b)
		}
	}()
}

// idOf reads a pt.id reply: the UID and the fixture version.
func idOf(lines []string) (uid, fw string) {
	id, _ := ptproto.FindID(lines)
	return id.UID, id.Version
}

// reidentify asks b who it is and, when that changed, takes the new board's word.
func (s *Server) reidentify(b *ptboard.Board) {
	lines, sent, err := b.TrySend("pt.id", ptboard.ExpectFor("pt.id"), ptboard.TimeoutFor("pt.id"))
	if !sent || err != nil {
		return
	}
	uid, fw := idOf(lines)
	if uid == "" {
		return
	}
	s.conn.mu.Lock()
	s.conn.answered, s.conn.answeredBoard = time.Now(), b
	s.conn.mu.Unlock()
	s.mu.Lock()
	if s.board != b {
		s.mu.Unlock()
		return
	}
	oldUID, oldFW := s.uid, s.caps.Version
	s.mu.Unlock()
	if strings.EqualFold(uid, oldUID) && (fw == "" || fw == oldFW) {
		return
	}
	caps, cerr := b.Caps()
	s.mu.Lock()
	if s.board != b {
		s.mu.Unlock()
		return
	}
	s.uid = uid
	if cerr == nil {
		s.caps = caps
	}
	s.mu.Unlock()
	if oldUID == "" || strings.EqualFold(uid, oldUID) {
		return
	}
	// Another board: its converters are not known yet, and the old board's
	// clock reading is not this one's.
	s.Ports.ForBoard(uid)
	s.conn.mu.Lock()
	s.conn.clock = boardClock{}
	s.conn.mu.Unlock()
	s.say(m("go.conn.board_changed", "old", tail6(oldUID), "new", tail6(uid), "fw", fw))
}

func tail6(uid string) string {
	if len(uid) > 6 {
		return "…" + uid[len(uid)-6:]
	}
	return uid
}
