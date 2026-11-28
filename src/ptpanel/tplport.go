package ptpanel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"PortTool/src/calstore"
	"PortTool/src/ptplan"
	"PortTool/src/ptproto"
)

// A template carried to another PC (decision 194, PORTTOOL-FLOW.md C.3.10
// 「导出 / 导入」): one version's configuration, the criteria plan in use and
// the AI / AO ranges. The reference-board registration stays per station.

const tplFileFormat = "porttool-template"

type tplFile struct {
	Format   string          `json:"format"`
	Schema   int             `json:"schema"`
	Template tplFileTpl      `json:"template"`
	Plan     tplFilePlan     `json:"plan"`
	Ranges   calstore.Ranges `json:"ranges"`
}

type tplFileTpl struct {
	Name string    `json:"name"`
	Ver  int       `json:"ver"`
	Cfg  stageCfgs `json:"cfg"`
}

type tplFilePlan struct {
	File    string          `json:"file"`
	Content json.RawMessage `json:"content"`
}

// tplExport builds the file for one saved version.
func tplExport(r tplRef) (tplFile, error) {
	cfg, err := tplLoad(r)
	if err != nil {
		return tplFile{}, err
	}
	name := criteriaPlanName()
	path, err := safePlanPath(name)
	if err != nil {
		return tplFile{}, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return tplFile{}, err
	}
	if !json.Valid(b) {
		return tplFile{}, fmt.Errorf("plan %s is not JSON", name)
	}
	return tplFile{Format: tplFileFormat, Schema: 1,
		Template: tplFileTpl{Name: tplName(r.ID), Ver: r.Ver, Cfg: cfg},
		Plan:     tplFilePlan{File: filepath.Base(path), Content: b},
		Ranges:   cfg.Ranges}, nil
}

// tplCheckFile refuses a file that cannot be applied whole; nothing is changed yet.
func tplCheckFile(data []byte) (tplFile, *msg) {
	var f tplFile
	if err := json.Unmarshal(data, &f); err != nil || f.Format != tplFileFormat {
		return f, ref(m("go.tpl.import.not_ours"))
	}
	if f.Schema != 1 {
		return f, ref(m("go.tpl.import.newer"))
	}
	if strings.TrimSpace(f.Template.Name) == "" || f.Template.Ver < 1 {
		return f, ref(m("go.tpl.import.no_template"))
	}
	for _, st := range cfgStageList {
		c := *f.Template.Cfg.of(st)
		if c.Duration == "" {
			c.Duration = cfgStages[st]
		}
		if bad := c.check(st, ptproto.Caps{}, false); bad != nil {
			return f, ref(m("go.tpl.import.bad_cfg", "detail", *bad))
		}
	}
	def := calstore.DefaultRanges()
	for n, v := range f.Ranges {
		if _, ok := def[n]; !ok || !v.ValidFor(n) {
			return f, ref(m("go.tpl.import.bad_ranges", "channel", n, "range", string(v)))
		}
	}
	file := f.Plan.File
	if file == "" || strings.ContainsAny(file, `/\`) || !strings.HasSuffix(file, ".json") || file != filepath.Base(file) {
		return f, ref(m("go.tpl.import.bad_plan", "detail", "file name "+strconv.Quote(file)))
	}
	if _, err := ptplan.Parse(f.Plan.Content); err != nil {
		return f, ref(m("go.tpl.import.bad_plan", "detail", err.Error()))
	}
	return f, nil
}

// sameJSON compares two JSON texts by value: layout and escaping do not count.
func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// tplImportPlan writes the plan into the plans folder: an identical file is
// kept, a different one under the same name is left alone and the import gets
// a free name. Returns the name used and what happened.
func tplImportPlan(p tplFilePlan) (string, msg, error) {
	base := strings.TrimSuffix(p.File, ".json")
	for i := 0; ; i++ {
		name := p.File
		if i == 1 {
			name = base + "-imported.json"
		} else if i > 1 {
			name = base + "-imported-" + strconv.Itoa(i) + ".json"
		}
		path, err := safePlanPath(name)
		if err != nil {
			return "", msg{}, err
		}
		old, err := os.ReadFile(path)
		if err == nil {
			if sameJSON(old, p.Content) {
				return name, m("go.tpl.import.plan_same", "file", name), nil
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", msg{}, err
		}
		var out bytes.Buffer
		if err := json.Indent(&out, p.Content, "", "  "); err != nil {
			return "", msg{}, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", msg{}, err
		}
		if err := os.WriteFile(path, append(out.Bytes(), '\n'), 0o644); err != nil {
			return "", msg{}, err
		}
		if i == 0 {
			return name, m("go.tpl.import.plan_new", "file", name), nil
		}
		return name, m("go.tpl.import.plan_renamed", "file", name, "was", p.File), nil
	}
}

// tplImportTpl finds the same template already here, else saves a copy under
// "<name><suffix>"; an existing one is never overwritten.
func tplImportTpl(t tplFileTpl, suffix, defaultName string) (tplRef, msg, error) {
	cfg := loadStageCfgsFrom(t.Cfg)
	same := func(r tplRef) bool {
		have, err := tplLoad(r)
		return err == nil && sameCfg(loadStageCfgsFrom(have), cfg)
	}
	newName := t.Name
	if newName == defaultTplName && defaultName != "" {
		newName = defaultName
	}
	newName += suffix
	list := tplList()
	taken := map[string]bool{}
	for _, r := range list {
		// Only the latest version counts as the same: the draft becomes the
		// imported configuration and the window edits the latest version.
		if r.Name == t.Name && t.Ver == r.Ver && same(r) {
			return r, m("go.tpl.import.tpl_same", "name", r.Name, "ver", r.Ver), nil
		}
		if r.Name == newName && same(r) {
			return r, m("go.tpl.import.tpl_same", "name", r.Name, "ver", r.Ver), nil
		}
		taken[r.Name] = true
	}
	// A different template under the same name gets a number, never a twin.
	for base, n := newName, 2; taken[newName]; n++ {
		newName = base + " " + strconv.Itoa(n)
	}
	r, err := tplCreate(newName, cfg)
	if err != nil {
		return tplRef{}, msg{}, err
	}
	return r, m("go.tpl.import.tpl_new", "name", newName), nil
}

// busy says whether any station is running a test: the plan must not change under it.
func (st *Stations) busy() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, x := range st.list {
		x.srv.full.mu.Lock()
		full := x.srv.full.running
		x.srv.full.mu.Unlock()
		if full || x.srv.libBusy() {
			return true
		}
	}
	return false
}

// handleTplExport answers GET ?id= with the template's latest version as a download.
func (st *Stations) handleTplExport(w http.ResponseWriter, r *http.Request) {
	tplMu.Lock()
	defer tplMu.Unlock()
	id := r.URL.Query().Get("id")
	if !tplIDRe.MatchString(id) || tplLatest(id) == 0 {
		writeErr(w, 404, m("go.tpl.failed", "detail", "no template "+strconv.Quote(id)))
		return
	}
	f, err := tplExport(tplRef{ID: id, Ver: tplLatest(id)})
	if err != nil {
		writeErr(w, 500, m("go.tpl.failed", "detail", err.Error()))
		return
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // the plan's text stays as written
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		writeErr(w, 500, m("go.tpl.failed", "detail", err.Error()))
		return
	}
	name := fmt.Sprintf("porttool-template-%s-v%d.json", f.Template.Name, f.Template.Ver)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	_, _ = w.Write(b.Bytes())
}

// handleTplImport applies an exported file: the plan goes into the plans
// folder and is chosen, the template is found or copied, and the draft becomes
// it, ranges included. A file that does not check out changes nothing.
func (st *Stations) handleTplImport(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Data        string `json:"data"`
		Suffix      string `json:"suffix"`       // 「（导入）」 in the page's language
		DefaultName string `json:"default_name"` // the default template's name in it
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&b) != nil {
		writeErr(w, 400, m("go.station.bad_request"))
		return
	}
	reply := func(code int, x map[string]any) {
		x["list"], x["using"] = tplList(), tplCurrent()
		writeJSON(w, code, x)
	}
	f, bad := tplCheckFile([]byte(b.Data))
	if bad != nil {
		tplMu.Lock()
		defer tplMu.Unlock()
		reply(200, map[string]any{"error": *bad})
		return
	}
	if st.busy() {
		tplMu.Lock()
		defer tplMu.Unlock()
		reply(200, map[string]any{"error": m("go.tpl.import.busy")})
		return
	}
	tplMu.Lock()
	defer tplMu.Unlock()
	fail := func(err error) { reply(200, map[string]any{"error": m("go.tpl.failed", "detail", err.Error())}) }
	plan, planSaid, err := tplImportPlan(f.Plan)
	if err != nil {
		fail(err)
		return
	}
	f.Template.Cfg.Ranges = f.Ranges
	tr, tplSaid, err := tplImportTpl(f.Template, b.Suffix, b.DefaultName)
	if err != nil {
		fail(err)
		return
	}
	// The draft is the imported configuration, so this PC's ranges become the file's.
	err = saveStageCfgs(loadStageCfgsFrom(f.Template.Cfg))
	if err == nil {
		err = setCriteriaPlan(plan)
	}
	if err != nil {
		fail(err)
		return
	}
	st.mu.Lock()
	for _, x := range st.list {
		x.srv.clearLib() // results judged by the old limits (decision 30)
	}
	st.mu.Unlock()
	reply(200, map[string]any{"id": tr.ID, "done": []msg{tplSaid, planSaid, m("go.tpl.import.ranges")}})
}
