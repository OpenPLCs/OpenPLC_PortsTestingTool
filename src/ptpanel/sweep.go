package ptpanel

// Swept required inputs (user 2026-12-14): the user-level test runs RS232,
// RS485 and CAN on every baud the board states in pt.caps, and the network
// transfer by DHCP and then on a fixed address. The fixture's own steps
// (functional, aging) and R&D keep the configured value: there one value
// proves the hardware, the values differ only in the firmware's settings.

import (
	"context"
	"time"

	"PortTool/src/ptitems"
	"PortTool/src/ptproto"
	"PortTool/src/ptreport"
)

// sweepPicks expands each swept pick of the user-level test into one run per
// value, in the board's order, before the picks that follow it. With a
// duration the configured pick stays too, for the timed part; without one the
// sweep already holds its value.
func sweepPicks(st ptitems.Stage, picks []ItemPick, caps ptproto.Caps, d time.Duration) []ItemPick {
	if st != ptitems.User {
		return picks
	}
	var out []ItemPick
	for _, p := range picks {
		values := p.Item.SweepValues(caps)
		if len(values) == 0 {
			out = append(out, p)
			continue
		}
		param := p.Item.Sweep.Param
		for _, v := range values {
			q := p
			q.Params = map[string]string{}
			for k, pv := range p.Params {
				q.Params[k] = pv
			}
			q.Params[param] = v
			q.Sweep = param + "=" + v
			// Against the reference board CAN's two ends run one rate (decision 135).
			if p.Item.Port == "can" && param == "baud" && p.Peer == ptitems.PeerRef {
				q.RefParams = map[string]string{"baud": v}
			}
			out = append(out, q)
		}
		if d > 0 {
			out = append(out, p)
		}
	}
	return out
}

// sweepRunner fills in the fixed address of the eth sweep's second run: the
// one the board was given by DHCP (boardip.go), so it is on this PC's network
// and no address is written into PortTool. Without one the run is an error
// before the board is touched.
func (s *Server) sweepRunner(run ItemRunner) ItemRunner {
	return func(ctx context.Context, picks []ItemPick, timed bool) ptreport.StepResult {
		out := make([]ItemPick, len(picks))
		for i, p := range picks {
			out[i] = p
			if p.Params["ip"] != ptitems.StaticIP {
				continue
			}
			s.mu.Lock()
			addr := s.ip.addr
			s.mu.Unlock()
			if addr == "" {
				return ptreport.StepResult{Outcome: ptreport.OutcomeError,
					Reason: "no address from DHCP to set as the fixed one: run the DHCP transfer first"}
			}
			q := map[string]string{}
			for k, v := range p.Params {
				q[k] = v
			}
			q["ip"] = addr
			out[i].Params = q
		}
		return run(ctx, out, timed)
	}
}
