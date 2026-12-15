package ptship

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var toolVersionRE = regexp.MustCompile(`const version = "([^"]+)"`)

// TestFixtureVersionMatchesTool keeps the shipped fixture version equal to the
// tool version (both compiled in, no external repo): they are one release set
// (decision 120) and currently share the exact version. If a fixture ever
// ships a different third number, the delivery build (tools/ptbuild) catches
// it against the built image's VERSION; this test catches a silent drift in a
// plain build. Bump both together.
func TestFixtureVersionMatchesTool(t *testing.T) {
	// src/ptship -> src -> cmd/porttool/main.go
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(filepath.Dir(here), "cmd", "porttool", "main.go")
	b, err := os.ReadFile(main)
	if err != nil {
		t.Fatalf("reading %s: %v", main, err)
	}
	m := toolVersionRE.FindSubmatch(b)
	if m == nil {
		t.Fatalf("no `const version` in %s", main)
	}
	if got := string(m[1]); got != FixtureVersion {
		t.Errorf("ptship.FixtureVersion is %q but the tool version is %q; bump them together (decision 120, 258)", FixtureVersion, got)
	}
}
