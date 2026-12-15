package ptitems

import (
	"slices"
	"sort"
	"testing"

	"PortTool/src/ptplan"
	"PortTool/src/ptspec"
)

// codeJudged are spec keys an item judges in code rather than through a plan
// step: ptlib/knxext.go, and the DO card's 输出低 row (ptlib/live.go).
var codeJudged = map[string]string{"knx.ext.lost_to_pc": "knx.ext", "knx.ext.lost_to_board": "knx.ext", "dout.low.max_v": "dout.manual"}

// A spec's 适用 says "user" exactly when a user-level item judges by it: the
// user-level test runs the demo, and R&D-only checks are the fixture's
// (decision 257; spec review 2026-12-14). Keys only a whole-plan run judges
// (porttool run: identity, hold steps, ...) belong to no item and are not
// asked here; the bench smoke plan runs the fixture firmware only.
func TestSpecFirmwareFollowsTheStages(t *testing.T) {
	plan, err := ptplan.Load(planPath)
	if err != nil {
		t.Fatal(err)
	}
	idx := map[string]int{}
	for i, s := range plan.Steps {
		idx[s.ID] = i
	}
	userKeys, seen := map[string]bool{}, map[string]bool{}
	for _, it := range Catalogue {
		user := it.In(User)
		for _, id := range it.Criteria {
			i, ok := idx[id]
			if !ok {
				continue
			}
			steps := []ptplan.Step{plan.Steps[i]}
			if i > 0 && plan.Steps[i-1].IsRefCompanion() {
				steps = append(steps, plan.Steps[i-1])
			}
			for _, s := range steps {
				for _, c := range s.Checks {
					if c.Spec != "" {
						seen[c.Spec], userKeys[c.Spec] = true, userKeys[c.Spec] || user
					}
				}
			}
		}
		for _, k := range it.LimitSpecs {
			seen[k], userKeys[k] = true, userKeys[k] || user
		}
	}
	for k, id := range codeJudged {
		it, ok := byID(id)
		if !ok {
			t.Fatalf("%s judged by %s, which is not in the catalogue", k, id)
		}
		seen[k], userKeys[k] = true, userKeys[k] || it.In(User)
	}
	smoke, err := ptplan.Load("../plans/bench-smoke.json")
	if err != nil {
		t.Fatal(err)
	}
	inPlan := map[string]bool{}
	for _, s := range plan.Steps {
		for _, c := range s.Checks {
			inPlan[c.Spec] = true
		}
	}
	for _, s := range smoke.Steps {
		for _, c := range s.Checks {
			if !inPlan[c.Spec] {
				seen[c.Spec] = true
			}
		}
	}
	var wrong []string
	for _, s := range ptspec.All() {
		if !seen[s.Key] {
			continue
		}
		if says := slices.Contains(s.Firmware, "user"); says != userKeys[s.Key] {
			wrong = append(wrong, s.Key)
		}
	}
	sort.Strings(wrong)
	for _, k := range wrong {
		t.Errorf("%s: firmware says user=%v, a user-level item judges it=%v", k, !userKeys[k], userKeys[k])
	}
}
