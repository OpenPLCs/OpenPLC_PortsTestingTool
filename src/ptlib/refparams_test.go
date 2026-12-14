package ptlib

import (
	"testing"

	"PortTool/src/ptitems"
	"PortTool/src/ptplan"
	"PortTool/src/ptproto"
)

// The reference board echoes CAN at its registered rate (decision 135), unless
// the pick says what the reference board runs: a user-level baud sweep moves
// both ends together (user 2026-12-14).
func TestRefStepParams(t *testing.T) {
	step := ptplan.Params{"mode": "echo", "baud": "500000"}
	for _, c := range []struct {
		name     string
		port     string
		override map[string]string
		want     string
	}{
		{"registered rate", "can", nil, "250000"},
		{"the pick's rate", "can", map[string]string{"baud": "1000000"}, "1000000"},
		{"not CAN: the step's own", "din", nil, "500000"},
		{"not CAN, override still applies", "din", map[string]string{"baud": "9600"}, "9600"},
	} {
		got := refStepParams(c.port, step, 250000, c.override)
		if got["baud"] != c.want || got["mode"] != "echo" {
			t.Errorf("%s: %v, want baud %s and mode kept", c.name, got, c.want)
		}
	}
	if step["baud"] != "500000" {
		t.Error("the plan's step was changed in place")
	}
}

func TestBuildCarriesTheReferenceBoardsParams(t *testing.T) {
	plan, err := ptplan.Load("../plans/station6-poweron.json")
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := build(ptitems.Catalogue, plan, ptproto.Caps{},
		[]Pick{{ID: "can.peer", On: true, Peer: ptitems.PeerRef, RefParams: map[string]string{"baud": "125000"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j.item.ID == "can.peer" && j.refParams["baud"] != "125000" {
			t.Errorf("job's reference params %v", j.refParams)
		}
	}
}
