package ptspec

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// restoreInitial puts the package back on the compiled-in table after a test
// that switched it to a file.
func restoreInitial(t *testing.T) {
	t.Cleanup(func() {
		use(initial())
		source = Source{}
	})
}

func TestUseFileWritesTheInitialValuesWhenMissing(t *testing.T) {
	restoreInitial(t)
	path := filepath.Join(t.TempDir(), FileName)
	src, err := UseFile(path)
	if err != nil || !src.Created || src.Edited || src.Path != path {
		t.Fatalf("UseFile on a missing file = %+v, %v", src, err)
	}
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, Initial()) {
		t.Fatal("the file written is not the initial values")
	}
	if Label() != Version() {
		t.Fatalf("an unedited table is labelled %q", Label())
	}
}

// edit rewrites one spec's number in the file at path.
func edit(t *testing.T, path, key string, min float64) {
	t.Helper()
	var tb Table
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &tb); err != nil {
		t.Fatal(err)
	}
	for i := range tb.Specs {
		if tb.Specs[i].Key == key {
			tb.Specs[i].Min = &min
		}
	}
	out, _ := json.MarshalIndent(tb, "", "  ")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnEditedFileIsUsedAndMarked(t *testing.T) {
	restoreInitial(t)
	path := filepath.Join(t.TempDir(), FileName)
	if _, err := UseFile(path); err != nil {
		t.Fatal(err)
	}
	edit(t, path, "eth.down.rate_min", 70000)
	src, err := UseFile(path)
	if err != nil || !src.Edited || src.Hash == "" {
		t.Fatalf("an edited file = %+v, %v", src, err)
	}
	if s, _ := Get("eth.down.rate_min"); s.Min == nil || *s.Min != 70000 {
		t.Fatalf("the edited number is not in use: %+v", s)
	}
	if !strings.Contains(Label(), "edited") || !strings.Contains(Label(), src.Hash) {
		t.Fatalf("an edited table is labelled %q", Label())
	}

	// Re-indenting alone is not an edit.
	if err := Reset(path); err != nil {
		t.Fatal(err)
	}
	var tb Table
	b, _ := os.ReadFile(path)
	_ = json.Unmarshal(b, &tb)
	out, _ := json.MarshalIndent(tb, "", "\t")
	_ = os.WriteFile(path, out, 0o644)
	if src, err := UseFile(path); err != nil || src.Edited {
		t.Fatalf("a re-indented file counts as edited: %+v, %v", src, err)
	}
}

func TestABrokenFileIsRefusedAndResetMends(t *testing.T) {
	restoreInitial(t)
	path := filepath.Join(t.TempDir(), FileName)
	if _, err := UseFile(path); err != nil {
		t.Fatal(err)
	}
	before := Label()
	_ = os.WriteFile(path, []byte(`{"schema":1,"version":"x","specs":[{"key":"Bad"}]}`), 0o644)
	if _, err := UseFile(path); err == nil {
		t.Fatal("a broken file was accepted")
	}
	if Label() != before {
		t.Fatal("a refused file changed the table in use")
	}
	if err := Reset(path); err != nil {
		t.Fatal(err)
	}
	if src := InUse(); src.Edited || src.Path != path {
		t.Fatalf("after Reset: %+v", src)
	}
}
