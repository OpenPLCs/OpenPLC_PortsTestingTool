package ptspec

// The fixed consistency checks of decision 255 that live in this repository:
// the plans and the code against the spec table. The ones that cross into
// other repositories ($PROD's PORT-SPECS.md, T3-27) are P-series checks in
// $TEST.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"PortTool/src/ptcheck"
)

// repoRoot is two levels up from src/ptspec.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestEmbeddedTable(t *testing.T) {
	if _, err := Parse(raw); err != nil {
		t.Fatal(err)
	}
	if len(All()) == 0 {
		t.Fatal("the spec table is empty")
	}
}

// shippedPlans is every plan that goes out with PortTool.
func shippedPlans(t *testing.T) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), "src", "plans", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no plans found: %v", err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = b
	}
	return out
}

type rawPlan struct {
	Steps []struct {
		ID     string           `json:"id"`
		Checks []map[string]any `json:"checks"`
	} `json:"steps"`
}

// TestPlansWriteNoNumbers: every check in a shipped plan names a spec and
// writes no comparison of its own, and every key it names is in the table.
func TestPlansWriteNoNumbers(t *testing.T) {
	for name, b := range shippedPlans(t) {
		var p rawPlan
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, s := range p.Steps {
			for _, c := range s.Checks {
				for _, k := range []string{"op", "min", "max", "value", "unit"} {
					if _, ok := c[k]; ok {
						t.Errorf("%s step %s: check on %v writes %q; take it from the spec table instead (decision 255)", name, s.ID, c["field"], k)
					}
				}
				key, _ := c["spec"].(string)
				if key == "" {
					t.Errorf("%s step %s: check on %v names no spec", name, s.ID, c["field"])
					continue
				}
				if _, ok := Get(key); !ok {
					t.Errorf("%s step %s: spec %s is not in the table", name, s.ID, key)
				}
			}
		}
	}
}

// specUse finds every key named anywhere this repository can name one: the
// plans' "spec" fields and string literals in Go source.
func specUse(t *testing.T) map[string][]string {
	t.Helper()
	use := map[string][]string{}
	for name, b := range shippedPlans(t) {
		var p rawPlan
		if err := json.Unmarshal(b, &p); err != nil {
			t.Fatal(err)
		}
		for _, s := range p.Steps {
			for _, c := range s.Checks {
				if key, _ := c["spec"].(string); key != "" {
					use[key] = append(use[key], name)
				}
			}
		}
	}
	// A key is a whole string literal, or the key half of a "field=key" pair.
	lit := regexp.MustCompile(`["=]([a-z0-9]+(?:\.[a-z0-9_]+)+)"`)
	root := repoRoot(t)
	for _, dir := range []string{"src", "TestCase", "tools"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			for _, m := range lit.FindAllStringSubmatch(string(b), -1) {
				if _, ok := Get(m[1]); ok {
					rel, _ := filepath.Rel(root, path)
					use[m[1]] = append(use[m[1]], filepath.ToSlash(rel))
				}
			}
			return nil
		})
	}
	return use
}

// TestEverySpecIsUsed: a spec nobody judges by is the drift decision 24 was
// afraid of. Specs used only outside this repository (T3-27 in $TEST) are
// listed in externalUse and checked by $TEST's P-series instead.
func TestEverySpecIsUsed(t *testing.T) {
	use := specUse(t)
	var unused []string
	for _, k := range Keys() {
		if len(use[k]) == 0 && !externalUse[k] {
			unused = append(unused, k)
		}
	}
	sort.Strings(unused)
	for _, k := range unused {
		t.Errorf("spec %s is used by no plan and no code; delete it or use it", k)
	}
}

// externalUse are keys judged only outside this repository.
var externalUse = map[string]bool{}

// TestCardDefaultsComeFromTheTable: a card parameter's default limit
// (ptitems limit(), decision 164) is either "" (record only) or a
// ptspec.Limit call - never a number typed into the catalogue.
func TestCardDefaultsComeFromTheTable(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "src", "ptitems", "ptitems.go"))
	if err != nil {
		t.Fatal(err)
	}
	// The third argument of limit(..., ParamX, <default>).
	re := regexp.MustCompile(`Param[A-Za-z]+, ("[^"]*"|ptspec\.Limit\("[^"]+"\))\)`)
	found := 0
	for _, m := range re.FindAllStringSubmatch(string(b), -1) {
		found++
		if strings.HasPrefix(m[1], `"`) && m[1] != `""` {
			t.Errorf("ptitems: a card limit defaults to %s; name a spec with ptspec.Limit instead (decision 255)", m[1])
		}
	}
	if found == 0 {
		t.Fatal("found no limit() defaults in ptitems.go; the pattern above no longer matches the catalogue")
	}
}

// TestNoBoardCheckLiterals: the aging task's checks in the board's own form
// ("field:op:value", PORTTOOL-FLOW.md C.3.9) are built from the table, never
// typed in. Two literals are left in agetask.go: the head of the window built
// from the card's ppm_max (the number is the card's, decision 164), and the
// record-only window used when the card sets none: it judges nothing.
func TestNoBoardCheckLiterals(t *testing.T) {
	re := regexp.MustCompile(`"[a-z0-9_]+:(eq|ne|range|contains):[^"]*"`)
	allowed := map[string]bool{`"ppm:range:-"`: true, `"ppm:range:-1000000:1000000"`: true}
	root := repoRoot(t)
	_ = filepath.WalkDir(filepath.Join(root, "src"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, _ := os.ReadFile(path)
		for _, m := range re.FindAllString(string(b), -1) {
			if !allowed[m] {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s: board check %s is typed in; build it from the spec table (decision 255)", filepath.ToSlash(rel), m)
			}
		}
		return nil
	})
}

func TestResolve(t *testing.T) {
	key := Keys()[0]
	c := ptcheck.Check{Field: "f", Spec: key, Note: "n"}
	if err := Resolve(&c); err != nil {
		t.Fatal(err)
	}
	s, _ := Get(key)
	if c.Op != s.Op || c.Spec != key || c.Note != "n" || c.Field != "f" {
		t.Fatalf("resolved to %+v from %+v", c, s)
	}

	again := c
	if err := Resolve(&again); err != nil || again != c {
		t.Fatalf("a resolved check read again: %v, %+v", err, again)
	}

	bad := c
	bad.Value, bad.Op, bad.Min, bad.Max = "different", ptcheck.OpEq, nil, nil
	if err := Resolve(&bad); err == nil {
		t.Fatal("a check with a spec and a different value of its own was accepted")
	}
	unknown := ptcheck.Check{Field: "f", Spec: "no.such.key"}
	if err := Resolve(&unknown); err == nil {
		t.Fatal("an unknown key was accepted")
	}
}

func TestParseRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"schema":   `{"schema":2,"version":"v","specs":[]}`,
		"version":  `{"schema":1,"specs":[]}`,
		"key":      `{"schema":1,"version":"v","specs":[{"key":"Eth","port":"eth","kind":"metric","firmware":["fixture"],"op":"eq","value":"1","status":"draft"}]}`,
		"twice":    `{"schema":1,"version":"v","specs":[{"key":"a.b","port":"a","kind":"metric","firmware":["fixture"],"op":"eq","value":"1","status":"draft"},{"key":"a.b","port":"a","kind":"metric","firmware":["fixture"],"op":"eq","value":"1","status":"draft"}]}`,
		"kind":     `{"schema":1,"version":"v","specs":[{"key":"a.b","port":"a","kind":"x","firmware":["fixture"],"op":"eq","value":"1","status":"draft"}]}`,
		"firmware": `{"schema":1,"version":"v","specs":[{"key":"a.b","port":"a","kind":"metric","firmware":["boot"],"op":"eq","value":"1","status":"draft"}]}`,
		"status":   `{"schema":1,"version":"v","specs":[{"key":"a.b","port":"a","kind":"metric","firmware":["fixture"],"op":"eq","value":"1","status":"ok"}]}`,
		"op":       `{"schema":1,"version":"v","specs":[{"key":"a.b","port":"a","kind":"metric","firmware":["fixture"],"op":"range","status":"draft"}]}`,
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLimit(t *testing.T) {
	for _, k := range []string{"ain.expect.tol_pct", "rtc.lsefreq.drift_max_ppm", "rtc.lsemargin.start_ms_max", "eth.wait_max_us", "eth.down.rate_min"} {
		if Limit(k) == "" {
			t.Errorf("%s has no single number", k)
		}
	}
}
