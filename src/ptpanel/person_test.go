package ptpanel

import (
	"testing"

	"PortTool/src/ptboard"
	"PortTool/src/ptitems"
	"PortTool/src/ptstages"
)

// DO's drop and PWM are checked by a person whatever the DO port's test
// method, and start unticked: ticked, the station needs somebody there (user
// 2026-12-14). The page says so in red (cfgPersonWarn, web/js/stagecfg.js).
func TestPersonItemsInEveryMethodAndOffByDefault(t *testing.T) {
	for _, id := range []string{"dout.drop", "dout.square"} {
		it, ok := catalogueItem(id)
		if !ok {
			t.Fatalf("%s is not in the catalogue", id)
		}
		for _, m := range []ptitems.Peer{ptitems.PeerRef, ptitems.PeerSelf, ptitems.PeerExt} {
			c := stageCfg{Methods: map[string]ptitems.Peer{"dout": m}}
			if !c.inMethod(ptitems.Func, it, false) {
				t.Errorf("%s hidden with the DO method %s", id, m)
			}
		}
		if (stageCfg{}).on(ptitems.Func, it, false) {
			t.Errorf("%s starts ticked", id)
		}
		on := true
		c := stageCfg{Items: map[string]itemCfg{id: {On: &on}}}
		if !c.on(ptitems.Func, it, false) {
			t.Errorf("%s ticked does not run", id)
		}
		var found bool
		for _, p := range c.picks(ptitems.Func, cfgGoldenCaps(t), false, true) {
			if p.Item.ID == id {
				found = true
				if p.Peer != ptitems.PeerHuman {
					t.Errorf("%s runs with %s, want the person", id, p.Peer)
				}
			}
		}
		if !found {
			t.Errorf("%s ticked is not picked", id)
		}
	}
}

// A ticked person's check is not "no automatic route": the step starts and
// asks the person (user 2026-12-14).
func TestPersonItemDoesNotRefuseTheStep(t *testing.T) {
	useTempStageCfg(t)
	s := New()
	s.caps, s.board = cfgGoldenCaps(t), new(ptboard.Board)
	off := map[string]bool{}
	for _, p := range ptitems.Ports {
		off[p.Port] = p.Port != "dout"
	}
	on := true
	f := loadStageCfgs()
	f.RefUnused = true
	f.Func = stageCfg{Duration: "once", PortsOff: off, Items: map[string]itemCfg{"dout.drop": {On: &on}, "dout.square": {On: &on}}}
	if err := saveStageCfgs(f); err != nil {
		t.Fatal(err)
	}
	if why := s.configWhy(ptstages.Functional); why != nil {
		t.Errorf("refused: %v", *why)
	}
}
