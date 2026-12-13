package ptpanel

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"PortTool/src/stlink"
)

// The page reads and records the SWD clock of one ST-Link by its serial
// number; another ST-Link keeps its own (decision 252).
func TestStlinkSWDIsPerProbe(t *testing.T) {
	saved := stlink.RecordFile
	stlink.RecordFile = filepath.Join(t.TempDir(), "stlink_swd.json")
	t.Cleanup(func() { stlink.RecordFile = saved })
	s := New()
	ask := func(method, target, body string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleStlinkSWD(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		var j map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		j["status"] = float64(w.Code)
		return j
	}
	if j := ask("GET", "/api/stlink/swd?sn=AAA", ""); j["recorded"] != false || j["khz"] != float64(stlink.DefaultKHz) || j["default"] != float64(stlink.DefaultKHz) {
		t.Fatalf("no record yet: %v", j)
	}
	if j := ask("POST", "/api/stlink/swd", `{"sn":"AAA","khz":1000}`); j["khz"] != float64(1000) || j["recorded"] != true {
		t.Fatalf("record AAA: %v", j)
	}
	if j := ask("GET", "/api/stlink/swd?sn=BBB", ""); j["recorded"] != false || j["khz"] != float64(stlink.DefaultKHz) {
		t.Errorf("BBB took AAA's clock: %v", j)
	}
	if j := ask("GET", "/api/stlink/swd?sn=AAA", ""); j["khz"] != float64(1000) {
		t.Errorf("AAA's record not kept: %v", j)
	}
	for _, bad := range []string{`{"sn":"","khz":1000}`, `{"sn":"AAA","khz":1234}`} {
		if j := ask("POST", "/api/stlink/swd", bad); j["status"] != float64(400) {
			t.Errorf("%s was taken: %v", bad, j)
		}
	}
}
