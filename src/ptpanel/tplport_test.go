package ptpanel

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"PortTool/src/calstore"
	"PortTool/src/ptitems"
)

// Template export / import (decision 194): each "PC" is its own templates,
// configuration and plans folders.

const shippedPlan = "station6-poweron.json"

// onPC points the panel at a fresh PC holding the shipped plan; it returns the plans folder.
func onPC(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	TemplatesDir = filepath.Join(dir, "templates")
	StageCfgFile = filepath.Join(dir, "porttool_stagecfg.json")
	PlanDir = filepath.Join(dir, "plans")
	t.Cleanup(func() { TemplatesDir, StageCfgFile, PlanDir = "", "", "" })
	b, err := os.ReadFile(filepath.Join("..", "plans", shippedPlan))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(PlanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(PlanDir, shippedPlan), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setCriteriaPlan(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = setCriteriaPlan("") })
	return PlanDir
}

// exportOnPC makes template "Line A" v2 with a 90-minute, 45 °C aging and AI1
// on current, and returns its exported file.
func exportOnPC(t *testing.T, st *Stations) []byte {
	t.Helper()
	h := st.Handler()
	_, out := stCall(t, h, "POST", "/api/templates", map[string]any{"act": "new", "name": "Line A"})
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("new template: %v", out)
	}
	f := loadStageCfgs()
	tm := 45
	f.Aging.Duration, f.Aging.TempMax = "90m", &tm
	f.Ranges["AI1"] = calstore.RangeCurrent
	f.Func.Methods = map[string]ptitems.Peer{"din": ptitems.PeerExt}
	if err := saveStageCfgs(f); err != nil {
		t.Fatal(err)
	}
	if _, out = stCall(t, h, "POST", "/api/templates", map[string]any{"act": "save", "id": id}); out["error"] != nil {
		t.Fatal(out["error"])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/templates/export?id="+id, nil))
	if rec.Code != 200 {
		t.Fatalf("export: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func importFile(t *testing.T, st *Stations, data []byte) map[string]any {
	t.Helper()
	_, out := stCall(t, st.Handler(), "POST", "/api/templates/import",
		map[string]any{"data": string(data), "suffix": " (imported)", "default_name": "Default"})
	return out
}

func doneKeys(out map[string]any) []string {
	var ks []string
	for _, d := range out["done"].([]any) {
		ks = append(ks, d.(map[string]any)["$t"].(string))
	}
	return ks
}

func tplNames() map[string]bool {
	n := map[string]bool{}
	for _, r := range tplList() {
		n[r.Name] = true
	}
	return n
}

// Exported on one PC, imported on another: a copy of the template, the same
// plan chosen, the ranges and the aging settings carried over.
func TestTemplateExportImportRoundTrip(t *testing.T) {
	st := newTestStations(t)
	onPC(t)
	file := exportOnPC(t, st)
	var f tplFile
	if err := json.Unmarshal(file, &f); err != nil || f.Template.Name != "Line A" || f.Template.Ver != 2 || f.Plan.File != shippedPlan {
		t.Fatalf("exported file: %v %+v", err, f.Template)
	}

	onPC(t)
	out := importFile(t, st, file)
	if out["error"] != nil {
		t.Fatal(out["error"])
	}
	if ks := doneKeys(out); ks[0] != "go.tpl.import.tpl_new" || ks[1] != "go.tpl.import.plan_same" {
		t.Errorf("said %v", ks)
	}
	if !tplNames()["Line A (imported)"] {
		t.Errorf("templates after import: %v", tplNames())
	}
	if criteriaPlanName() != shippedPlan {
		t.Errorf("criteria plan %q", criteriaPlanName())
	}
	d := loadStageCfgs()
	if d.Aging.Duration != "90m" || d.Aging.agingTemp() != 45 || d.Ranges["AI1"] != calstore.RangeCurrent {
		t.Errorf("draft after import: aging %q %d, AI1 %q", d.Aging.Duration, d.Aging.agingTemp(), d.Ranges["AI1"])
	}
	if d.Func.Methods["din"] != ptitems.PeerExt {
		t.Errorf("DI's test method not carried: %v", d.Func.Methods)
	}
}

// The same name and version with the same content is not copied again; a
// changed one is copied under the import name, never over the original.
func TestTemplateImportSkipsSameAndCopiesDifferent(t *testing.T) {
	st := newTestStations(t)
	onPC(t)
	file := exportOnPC(t, st)
	before := len(tplList())
	out := importFile(t, st, file)
	if out["error"] != nil || doneKeys(out)[0] != "go.tpl.import.tpl_same" || len(tplList()) != before {
		t.Fatalf("same template: %v, %d templates (was %d)", out, len(tplList()), before)
	}

	var f map[string]any
	_ = json.Unmarshal(file, &f)
	tpl := f["template"].(map[string]any)
	tpl["cfg"].(map[string]any)["aging"].(map[string]any)["duration"] = "2"
	changed, _ := json.Marshal(f)
	out = importFile(t, st, changed)
	if out["error"] != nil || doneKeys(out)[0] != "go.tpl.import.tpl_new" || len(tplList()) != before+1 {
		t.Fatalf("changed template: %v", out)
	}
	if orig, _ := tplLoad(tplRef{ID: out["id"].(string), Ver: 1}); orig.Aging.Duration != "2" {
		t.Errorf("the copy holds %q", orig.Aging.Duration)
	}
	for _, r := range tplList() {
		if r.Name == "Line A" {
			if c, _ := tplLoad(r); c.Aging.Duration != "90m" {
				t.Errorf("the original changed to %q", c.Aging.Duration)
			}
		}
	}
	// The same changed file again finds its copy.
	if out = importFile(t, st, changed); doneKeys(out)[0] != "go.tpl.import.tpl_same" || len(tplList()) != before+1 {
		t.Errorf("second import of the changed file: %v", out)
	}
}

// A plan file of the same name but other content stays; the import is saved
// under a free name and chosen.
func TestTemplateImportPlanNameCollision(t *testing.T) {
	st := newTestStations(t)
	onPC(t)
	file := exportOnPC(t, st)

	plans := onPC(t)
	mine := []byte(`{"local": "another plan with the shipped name"}`)
	if err := os.WriteFile(filepath.Join(plans, shippedPlan), mine, 0o644); err != nil {
		t.Fatal(err)
	}
	out := importFile(t, st, file)
	if out["error"] != nil || doneKeys(out)[1] != "go.tpl.import.plan_renamed" {
		t.Fatalf("collision: %v", out)
	}
	if got, _ := os.ReadFile(filepath.Join(plans, shippedPlan)); string(got) != string(mine) {
		t.Error("the plan already there was overwritten")
	}
	want := "station6-poweron-imported.json"
	if criteriaPlanName() != want {
		t.Errorf("criteria plan %q, want %q", criteriaPlanName(), want)
	}
	if _, err := os.Stat(filepath.Join(plans, want)); err != nil {
		t.Error(err)
	}
}

// A file that does not check out changes nothing.
func TestTemplateImportRejectsBadFiles(t *testing.T) {
	st := newTestStations(t)
	onPC(t)
	file := exportOnPC(t, st)
	edit := func(f func(m map[string]any)) []byte {
		var x map[string]any
		_ = json.Unmarshal(file, &x)
		f(x)
		b, _ := json.Marshal(x)
		return b
	}
	cases := []struct {
		want string
		data []byte
	}{
		{"go.tpl.import.not_ours", []byte("not json")},
		{"go.tpl.import.newer", edit(func(x map[string]any) { x["schema"] = 2 })},
		{"go.tpl.import.no_template", edit(func(x map[string]any) { x["template"].(map[string]any)["name"] = " " })},
		{"go.tpl.import.bad_cfg", edit(func(x map[string]any) {
			x["template"].(map[string]any)["cfg"].(map[string]any)["aging"].(map[string]any)["duration"] = "0"
		})},
		{"go.tpl.import.bad_ranges", edit(func(x map[string]any) { x["ranges"] = map[string]any{"AI1": "i420"} })},
		{"go.tpl.import.bad_plan", edit(func(x map[string]any) { x["plan"].(map[string]any)["content"] = map[string]any{"schema": 99} })},
		{"go.tpl.import.bad_plan", edit(func(x map[string]any) { x["plan"].(map[string]any)["file"] = "../x.json" })},
	}

	plans := onPC(t)
	for _, c := range cases {
		out := importFile(t, st, c.data)
		if e, _ := out["error"].(map[string]any); e == nil || e["$t"] != c.want {
			t.Errorf("%s: got %v", c.want, out["error"])
		}
	}
	if n := len(tplList()); n != 1 {
		t.Errorf("%d templates after rejected imports, want only the default", n)
	}
	if ents, _ := os.ReadDir(plans); len(ents) != 1 {
		t.Errorf("plans folder holds %d files", len(ents))
	}
	if criteriaPlanName() != shippedPlan {
		t.Errorf("criteria plan changed to %q", criteriaPlanName())
	}
}
