package ptitems

import "testing"

// What the functional test covers (user 2026-12-14): the KNX exchange with the
// PC, and DO's drop under load and PWM, both checked by a person. The
// user-level test redoes the functional test on the board package, so every
// functional item is a user-level item too (decision 127).
func TestFunctionalCoversKNXAndTheDOChecks(t *testing.T) {
	for _, id := range []string{"knx.ext", "dout.drop", "dout.square"} {
		it, ok := byID(id)
		if !ok {
			t.Errorf("%s is not in the catalogue", id)
			continue
		}
		if !it.In(Func) || !it.In(User) || !it.In(RD) {
			t.Errorf("%s runs in %v, want R&D, functional and user-level", id, it.Stages)
		}
	}
	if it, _ := byID("dout.drop"); !it.Asks() || it.Human != AnswerNumber || len(it.Criteria) == 0 {
		t.Errorf("dout.drop: a person types each DO's drop, judged by the plan: %+v", it)
	}
	if it, _ := byID("dout.square"); !it.Asks() || it.Human != AnswerYesNo {
		t.Errorf("dout.square: a person confirms the PWM on a scope: %+v", it)
	}
}

func TestEveryFunctionalItemIsAUserLevelItem(t *testing.T) {
	for _, it := range Catalogue {
		if it.In(Func) != it.In(User) {
			t.Errorf("%s: functional %v, user-level %v; the user-level test redoes the functional one", it.ID, it.In(Func), it.In(User))
		}
	}
}

// NeedsPerson says the item waits for a person: the configuration shows it in
// red so the station knows before it starts (user 2026-12-14).
func TestNeedsPerson(t *testing.T) {
	for id, want := range map[string]bool{"dout.drop": true, "dout.square": true, "knx.ext": false, "eth.xfer": false} {
		it, _ := byID(id)
		if it.Asks() != want {
			t.Errorf("%s asks a person: %v, want %v", id, it.Asks(), want)
		}
	}
}
