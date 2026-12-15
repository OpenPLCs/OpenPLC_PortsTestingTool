package ptlib

// knx.ext: the board and the PC exchanging telegrams (decision 246). With a KNX interface on this
// PC (USB or KNXnet/IP, the one picked in the connection block) the board and
// the PC send each other group telegrams over the real bus: the board writes,
// the PC must hear it; the PC writes, the board must hear it. Without an
// interface the item does not run and says so - the board's own loopback
// (knx.loop) is the test that needs nothing.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"PortTool/src/knxusb"
	"PortTool/src/ptboard"
	"PortTool/src/ptcheck"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
	"PortTool/src/ptspec"
)

const (
	knxExtItem = "knx.ext"
	// ReasonNoKNXPeer: no KNX interface on this PC to answer the board.
	ReasonNoKNXPeer = "knx_no_peer"
	// ReasonKNXExtShort: not every telegram reached the other side; detail says how many.
	ReasonKNXExtShort = "knx_ext_short"
	knxExtCount       = 5
	knxExtWait        = 2 * time.Second
)

// The two group addresses the loop writes to, out of the way of a building's
// own (main group 31 is free in most projects).
var (
	knxExtGABoard uint16 = 31<<11 | 7<<8 | 250 // 31/7/250, board -> PC
	knxExtGAPC    uint16 = 31<<11 | 7<<8 | 251 // 31/7/251, PC -> board
)

func (e *Engine) runKNXExt(ctx context.Context, j *job) (ptreport.Outcome, string, string) {
	if e.KNX == nil {
		return ptreport.OutcomeSkipped, ReasonNoKNXPeer, ""
	}
	peer, err := e.KNX()
	if err != nil {
		var why KNXUnavailable
		if errors.As(err, &why) {
			return ptreport.OutcomeSkipped, ReasonNoKNXPeer, why.Why
		}
		return ptreport.OutcomeSkipped, ReasonNoKNXPeer, err.Error()
	}
	defer peer.Close()

	att := ptreport.Attempt{N: 1, StartedAt: time.Now()}
	send := func(cmd string) error {
		att.Sent = append(att.Sent, cmd)
		lines, err := e.Board.Send(cmd, ptboard.ExpectOne, ptboard.DefaultTimeout)
		att.Raw = append(att.Raw, lines...)
		return err
	}
	events, unsub := e.Board.Subscribe(512)
	defer unsub()
	if err := send("pt.start knx mode=frames ga=none period=500"); err != nil {
		_ = send("pt.stop knx")
		o, d := e.recordErr(j, att, err)
		return o, "", d
	}
	defer func() { _ = send("pt.stop knx") }()

	// heard waits for a telegram to dst with value v on one side.
	pcHeard := func(dst uint16, v byte) bool {
		end := time.After(knxExtWait)
		for {
			select {
			case <-ctx.Done():
				return false
			case <-end:
				return false
			case ev, ok := <-peer.Events():
				if !ok {
					return false
				}
				if ev.Kind != knxusb.KindCon && ev.T.Group && ev.T.Dst == dst && ev.T.Value() == strconv.Itoa(int(v)) {
					return true
				}
			}
		}
	}
	inverted := 0 // received only with every byte inverted (decision 249)
	boardHeard := func(dst uint16, v byte) bool {
		end := time.After(knxExtWait)
		for {
			select {
			case <-ctx.Done():
				return false
			case <-end:
				return false
			case ev, ok := <-events:
				if !ok {
					return false
				}
				if ev.Kind != ptproto.LineFrame || ev.Frame.Port != "knx.rx" {
					continue
				}
				t, _, _, ok2 := boardTelegramRep(ev.Frame)
				if ok2 && t.Group && t.Dst == dst && t.Value() == strconv.Itoa(int(v)) {
					if get(ev.Frame, "crc") == "inv" {
						inverted++
					}
					return true
				}
			}
		}
	}

	toPC, toBoard := 0, 0
	for i := 0; i < knxExtCount && ctx.Err() == nil; i++ {
		v := byte(i + 1)
		if send(fmt.Sprintf("pt.set knx tx=%s:%d", knxusb.GAText(knxExtGABoard), v)) == nil && pcHeard(knxExtGABoard, v) {
			toPC++
		}
	}
	for i := 0; i < knxExtCount && ctx.Err() == nil; i++ {
		v := byte(i + 11)
		if peer.Send(knxusb.GroupWrite(0, knxExtGAPC, v)) == nil && boardHeard(knxExtGAPC, v) {
			toBoard++
		}
	}
	vals := [][2]string{
		{"board_to_pc", fmt.Sprintf("%d/%d", toPC, knxExtCount)},
		{"pc_to_board", fmt.Sprintf("%d/%d", toBoard, knxExtCount)},
		{"interface", peer.Name()},
	}
	if inverted > 0 {
		vals = append(vals, [2]string{"inverted", fmt.Sprintf("%d/%d", inverted, toBoard)})
	}
	e.change(j.item.ID, func(s *State) { s.Values = vals })
	for _, kv := range vals {
		att.SetExtra("knx_"+kv[0], kv[1])
	}
	att.DurationMS = time.Since(att.StartedAt).Milliseconds()
	if ctx.Err() != nil {
		att.Outcome = ptreport.OutcomeStopped
		e.addAttempts(j, att)
		return ptreport.OutcomeStopped, ReasonStopped, ""
	}
	// Judged by the port spec table (decision 255): nothing lost either way.
	lost := map[string]string{"lost_to_pc": strconv.Itoa(knxExtCount - toPC), "lost_to_board": strconv.Itoa(knxExtCount - toBoard)}
	checks := []ptcheck.Check{{Field: "lost_to_pc", Spec: "knx.ext.lost_to_pc"}, {Field: "lost_to_board", Spec: "knx.ext.lost_to_board"}}
	for i := range checks {
		if err := ptspec.Resolve(&checks[i]); err != nil {
			o, d := e.recordErr(j, att, err)
			return o, "", d
		}
	}
	got, pass := ptcheck.EvalAll(checks, func(f string) (string, bool) { v, ok := lost[f]; return v, ok })
	att.Checks = append(att.Checks, got...)
	if pass {
		att.Outcome = ptreport.OutcomePass
		e.addAttempts(j, att)
		return ptreport.OutcomePass, "", ""
	}
	att.Outcome = ptreport.OutcomeFail
	e.addAttempts(j, att)
	return ptreport.OutcomeFail, ReasonKNXExtShort, fmt.Sprintf("%d/%d, %d/%d", toPC, knxExtCount, toBoard, knxExtCount)
}
