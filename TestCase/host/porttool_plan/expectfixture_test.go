package testcase

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"PortTool/src/ptcheck"
	"PortTool/src/ptplan"
	"PortTool/src/ptship"
)

// TestExpectShippedFixtureResolvesAndRoundTrips: the identity step's porttool
// gate is written as expect:"shipped_fixture" (decision 258) and ptplan fills
// it with eq against the fixture this PortTool ships. Loading, writing the
// resolved plan back out and loading it again must give the same gate - the
// panel does exactly this round trip (fullPanel), so a plan that rejected its
// own resolved form would stall every full test.
func TestExpectShippedFixtureResolvesAndRoundTrips(t *testing.T) {
	src := filepath.Join("..", "..", "..", "src", "plans", "station6-poweron.json")
	plan, err := ptplan.Load(src)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	gate := identityPorttoolCheck(t, plan)
	if gate.Expect != ptcheck.ExpectShippedFixture {
		t.Fatalf("the porttool gate lost its expect marker: %+v", gate)
	}
	if gate.Op != ptcheck.OpEq || gate.Value != ptship.FixtureVersion {
		t.Fatalf("the porttool gate did not resolve to eq %s: %+v", ptship.FixtureVersion, gate)
	}

	// Write the resolved plan back out and read it again.
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "station6-poweron.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	plan2, err := ptplan.Load(path)
	if err != nil {
		t.Fatalf("reloading the resolved plan: %v", err)
	}
	gate2 := identityPorttoolCheck(t, plan2)
	if gate2.Op != ptcheck.OpEq || gate2.Value != ptship.FixtureVersion || gate2.Expect != ptcheck.ExpectShippedFixture {
		t.Fatalf("the gate changed on the round trip: %+v", gate2)
	}
}

// identityPorttoolCheck returns the identity step's check on the porttool field.
func identityPorttoolCheck(t *testing.T, plan ptplan.Plan) ptcheck.Check {
	t.Helper()
	for _, s := range plan.Steps {
		if s.ID != "identity" {
			continue
		}
		for _, c := range s.Checks {
			if c.Field == "porttool" {
				return c
			}
		}
	}
	t.Fatal("no identity step with a porttool check")
	return ptcheck.Check{}
}
