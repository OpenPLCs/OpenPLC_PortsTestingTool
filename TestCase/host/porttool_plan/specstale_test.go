package testcase

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"PortTool/src/ptpanel"
	"PortTool/src/ptspec"
)

// TestStateReportsAStalePortSpecsFile: when the port-specs.json beside the exe
// is an older version than this build's initial values - as an upgraded
// PortTool finds (decision 258) - /api/state carries a specStale field naming
// both versions, so the top bar can offer to put the initial values back. The
// file is never replaced on its own (decision 255).
func TestStateReportsAStalePortSpecsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ptspec.FileName)
	var raw map[string]any
	if err := json.Unmarshal(ptspec.Initial(), &raw); err != nil {
		t.Fatal(err)
	}
	raw["version"] = "2000-01-01-a" // older than any real table version
	b, _ := json.MarshalIndent(raw, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ptspec.UseFile(path); err != nil {
		t.Fatal(err)
	}
	// Put the compiled-in values back for every later test in the package.
	t.Cleanup(func() {
		_ = os.WriteFile(path, ptspec.Initial(), 0o644)
		_, _ = ptspec.UseFile(path)
	})

	pn := ptpanel.New()
	srv := httptest.NewServer(pn.Handler())
	t.Cleanup(func() { srv.Close(); pn.Close() })

	st := getJSON(t, srv, "/api/state")
	ss, ok := st["specStale"].(map[string]any)
	if !ok {
		t.Fatalf("state has no specStale while the file is stale: %v", st["specStale"])
	}
	if ss["fileVersion"] != "2000-01-01-a" {
		t.Errorf("specStale.fileVersion = %v, want 2000-01-01-a", ss["fileVersion"])
	}
	if ss["initialVersion"] != ptspec.InitialVersion() {
		t.Errorf("specStale.initialVersion = %v, want %v", ss["initialVersion"], ptspec.InitialVersion())
	}

	// After putting the initial values back, the field is gone.
	if _, err := ptspec.UseFile(func() string { _ = os.WriteFile(path, ptspec.Initial(), 0o644); return path }()); err != nil {
		t.Fatal(err)
	}
	if v := getJSON(t, srv, "/api/state")["specStale"]; v != nil {
		t.Errorf("specStale still present after reset: %v", v)
	}
}
