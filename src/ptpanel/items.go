package ptpanel

import (
	"net/http"
	"sync"

	"PortTool/src/ptboard"
	"PortTool/src/ptcheck"
	"PortTool/src/ptitems"
	"PortTool/src/ptlib"
	"PortTool/src/ptplan"
	"PortTool/src/ptproto"
	"PortTool/src/simboard"
)

// handleItems is the test-item catalogue as the connected board can run it,
// with each item's criteria resolved against the plan the panel judges by.
// $PROD/docs/modules/M4/PORTTOOL-FLOW.md C.3.6
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	caps := s.caps
	connected := s.board != nil
	s.mu.Unlock()
	if !connected {
		if r.URL.Query().Get("all") != "1" {
			writeJSON(w, 200, map[string]any{"connected": false, "ports": []any{}, "items": []any{}})
			return
		}
		// The template window configures every port without a board (C.3.10).
		caps = allPortsCaps()
	}

	steps := map[string][]ptcheck.Check{}
	var plan ptplan.Plan
	if path, err := safePlanPath(criteriaPlanName()); err == nil {
		if p, err := ptplan.Load(path); err == nil {
			plan = p
			for _, st := range plan.Steps {
				steps[st.ID] = st.Checks
			}
		}
	}

	infos, items := ptitems.ForCaps(caps)
	items = ptlib.ForPlan(items, plan)
	ports := make([]map[string]any, 0, len(infos))
	for _, pi := range infos {
		p, _ := caps.Port(pi.Port)
		ports = append(ports, map[string]any{
			"port": pi.Port, "label": m(pi.Label), "board": p.Board, "term": p.Term,
		})
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		crit := make([]map[string]any, 0, len(it.Criteria))
		byPeer := ptlib.CriteriaPeers(it, plan)
		for _, id := range it.Criteria {
			checks, ok := steps[id]
			// peers: which picked peer runs this step, so a configuration
			// card lists only the criteria of its peer (C.3.6 layer 3).
			crit = append(crit, map[string]any{"step": id, "checks": checks, "missing": !ok,
				"peers": byPeer[id]})
		}
		row := map[string]any{
			"id": it.ID, "port": it.Port, "channel": it.Channel,
			"name": m(it.Name), "goal": m(it.Goal), "how": m(it.How),
			"targets": it.Targets, "params": it.Params, "once": it.Once, "once_rd": it.OnceRD,
			"stages": it.Stages, "peers": it.ConfigPeers(), "loop": it.Offers(ptitems.PeerSelf), "rd_peers": it.RDPeers(), "asks": it.Asks(), "default_off": defaultOff(it),
			"exclusive": it.Exclusive, "criteria": crit,
			"ref": it.Ref, "human": it.Human, "live": it.Live, "load": it.Load, "watch_s": it.WatchS, "recover": it.Recover,
			"choices": it.Choices, "limits": it.Limits, "ranges": it.Ranges,
		}
		if it.Pending != "" {
			row["pending"] = m(it.Pending)
		}
		if it.Group != "" {
			row["group"] = it.Group
			t := groupText[it.Group]
			row["group_name"], row["group_goal"], row["group_how"] = m(t[0]), m(t[1]), m(t[2])
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"connected": true, "ports": ports, "items": out})
}

// groupText is each AI / AO group card's name, goal and steps (decisions 114, 174).
var groupText = map[string][3]string{
	"ain.read": {"lib.group.ain.read.name", "lib.group.ain.read.goal", "lib.group.ain.read.how"},
	"ain.cal":  {"lib.group.ain.cal.name", "lib.group.ain.cal.goal", "lib.group.ain.cal.how"},
	"aout.out": {"lib.group.aout.out.name", "lib.group.aout.out.goal", "lib.group.aout.out.how"},
	"aout.cal": {"lib.group.aout.cal.name", "lib.group.aout.cal.goal", "lib.group.aout.cal.how"},
}

// allPortsCaps is every port as the fixture firmware describes it, read once
// from the simulated board (the firmware's host build); without one, the
// catalogue's port names alone.
var allPortsCaps = sync.OnceValue(func() ptproto.Caps {
	// Open, not OpenPort: the caps are read off a board that is on, whatever
	// the simulated world says (decision 229).
	if rw, err := simboard.Open(); err == nil {
		defer rw.Close()
		if c, err := ptboard.New(rw, 64).Caps(); err == nil {
			return c
		}
	}
	var c ptproto.Caps
	for _, p := range ptitems.Ports {
		c.Ports = append(c.Ports, ptproto.Port{Name: p.Port})
	}
	return c
})
