package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withRepo points the package's repository root at a temporary folder.
func withRepo(t *testing.T) string {
	t.Helper()
	old := repo
	repo = t.TempDir()
	t.Cleanup(func() { repo = old })
	return repo
}

// BUILD.txt names the version, the one symbol and the $BOOT commit.
func TestBuildInfo(t *testing.T) {
	info := buildInfo("0.19.4", "abc123")
	for _, want := range []string{"version  0.19.4\n", "defines  PORTTOOL_ENABLE=1\n", "boot     abc123\n"} {
		if !strings.Contains(info, want) {
			t.Errorf("BUILD.txt %q lacks %q", info, want)
		}
	}
}

// start.sh fixture takes no symbols: a hardware variant is not built from the
// command line (the KNX TX circuit has one polarity, decision 266).
func TestRunFixtureFlags(t *testing.T) {
	withRepo(t)
	if err := run("fixture", []string{"--define", "X=1"}); err != errUsage {
		t.Errorf("fixture --define: %v, want the usage error", err)
	}
}

// flash --image reads the chosen folder: its image and its VERSION; a missing
// one says so, and only the shipped folder is told to run start.sh fixture.
func TestFixtureImageDir(t *testing.T) {
	r := withRepo(t)
	dir := filepath.Join(r, "Output", "fixture-old")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := fixtureImage(dir)
	if err == nil || !strings.Contains(err.Error(), "in that folder") {
		t.Errorf("missing image in --image folder: %v", err)
	}
	_, _, _, err = fixtureImage(fixtureDir())
	if err == nil || !strings.Contains(err.Error(), "start.sh fixture") {
		t.Errorf("missing shipped image: %v", err)
	}
	// Two data records at 0x08000000 and an end-of-file record.
	hex := ":020000040800F2\n:0400000001020304F2\n:00000001FF\n"
	if err := os.WriteFile(filepath.Join(dir, "OpenPLC_BootLoader.hex"), []byte(hex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("0.19.3"), 0o644); err != nil {
		t.Fatal(err)
	}
	hexPath, seg, v, err := fixtureImage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if hexPath != filepath.Join(dir, "OpenPLC_BootLoader.hex") || v != "0.19.3" || len(seg) != 4 || seg[0] != 1 {
		t.Errorf("got %s %q % x", hexPath, v, seg)
	}
	if got := repoPath("Output/fixture-old"); got != dir {
		t.Errorf("repoPath %s", got)
	}
}
