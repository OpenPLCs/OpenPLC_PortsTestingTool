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

// start.sh fixture with no flags is the shipped build, as before: Output/fixture,
// the simulated board rebuilt, VERSION the bare version.
func TestFixtureOptsShipped(t *testing.T) {
	r := withRepo(t)
	o, err := newFixtureOpts(nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if o.Out != filepath.Join(r, "Output", "fixture") || o.Tag != "" || !o.Sim || len(o.Defines) != 0 {
		t.Errorf("plain fixture: %+v", o)
	}
	if v := variantVersion("0.19.3", o.Tag); v != "0.19.3" {
		t.Errorf("shipped VERSION %q", v)
	}
	if o, _ := newFixtureOpts(nil, "", true); o.Sim {
		t.Error("--no-sim still rebuilds the simulated board")
	}
}

// A variant: its own folder, tag from the folder name, the symbols passed on,
// the simulated board left alone, VERSION naming the variant.
func TestFixtureOptsVariant(t *testing.T) {
	r := withRepo(t)
	o, err := newFixtureOpts([]string{"KNX_TX_IDLE_HIGH=1"}, "Output/fixture-txhigh", false)
	if err != nil {
		t.Fatal(err)
	}
	if o.Out != filepath.Join(r, "Output", "fixture-txhigh") {
		t.Errorf("out %s", o.Out)
	}
	if o.Tag != "txhigh" || o.Sim || len(o.Defines) != 1 || o.Defines[0] != "KNX_TX_IDLE_HIGH=1" {
		t.Errorf("variant: %+v", o)
	}
	if v := variantVersion("0.19.3", o.Tag); v != "0.19.3 txhigh" {
		t.Errorf("variant VERSION %q", v)
	}
	info := buildInfo("0.19.3 txhigh", o, "abc123")
	for _, want := range []string{"0.19.3 txhigh", "PORTTOOL_ENABLE=1 KNX_TX_IDLE_HIGH=1", "abc123"} {
		if !strings.Contains(info, want) {
			t.Errorf("BUILD.txt %q lacks %q", info, want)
		}
	}
	// An absolute folder is taken as it is.
	abs := filepath.Join(t.TempDir(), "fixture-x")
	if o, err := newFixtureOpts([]string{"A=1"}, abs, false); err != nil || o.Out != abs || o.Tag != "x" {
		t.Errorf("absolute --out: %+v %v", o, err)
	}
}

// What must not pass: a variant without its own folder, or into the shipped
// one; a malformed symbol; overriding PORTTOOL_ENABLE.
func TestFixtureOptsRefused(t *testing.T) {
	r := withRepo(t)
	cases := []struct {
		name    string
		defines []string
		out     string
		want    string
	}{
		{"variant without --out", []string{"KNX_TX_IDLE_HIGH=1"}, "", "--out"},
		{"variant into Output/fixture", []string{"KNX_TX_IDLE_HIGH=1"}, "Output/fixture", "shipped"},
		{"variant into Output/fixture, absolute", []string{"KNX_TX_IDLE_HIGH=1"}, filepath.Join(r, "Output", "fixture") + string(filepath.Separator), "shipped"},
		{"no value", []string{"KNX_TX_IDLE_HIGH"}, "Output/fixture-x", "NAME=VALUE"},
		{"lower-case name", []string{"knx=1"}, "Output/fixture-x", "NAME=VALUE"},
		{"shell characters", []string{"A=1;rm"}, "Output/fixture-x", "NAME=VALUE"},
		{"PORTTOOL_ENABLE", []string{"PORTTOOL_ENABLE=0"}, "Output/fixture-x", "PORTTOOL_ENABLE"},
	}
	for _, c := range cases {
		_, err := newFixtureOpts(c.defines, c.out, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error naming %q", c.name, err, c.want)
		}
	}
}

// The command line reaches newFixtureOpts: a variant without --out is refused
// before anything is built.
func TestRunFixtureFlags(t *testing.T) {
	withRepo(t)
	err := run("fixture", []string{"--define", "KNX_TX_IDLE_HIGH=1"})
	if err == nil || !strings.Contains(err.Error(), "--out") {
		t.Errorf("fixture --define without --out: %v", err)
	}
	if err := run("fixture", []string{"--define"}); err != errUsage {
		t.Errorf("--define with no value: %v", err)
	}
}

// flash --image reads the chosen folder: its image and its VERSION; a missing
// one says how to build that folder, not the shipped one.
func TestFixtureImageDir(t *testing.T) {
	r := withRepo(t)
	dir := filepath.Join(r, "Output", "fixture-txhigh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := fixtureImage(dir)
	if err == nil || !strings.Contains(err.Error(), "--out "+dir) {
		t.Errorf("missing variant image: %v", err)
	}
	_, _, _, err = fixtureImage(fixtureDir())
	if err == nil || strings.Contains(err.Error(), "--define") {
		t.Errorf("missing shipped image: %v", err)
	}
	// Two data records at 0x08000000 and an end-of-file record.
	hex := ":020000040800F2\n:0400000001020304F2\n:00000001FF\n"
	if err := os.WriteFile(filepath.Join(dir, "OpenPLC_BootLoader.hex"), []byte(hex), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("0.19.3 txhigh"), 0o644); err != nil {
		t.Fatal(err)
	}
	hexPath, seg, v, err := fixtureImage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if hexPath != filepath.Join(dir, "OpenPLC_BootLoader.hex") || v != "0.19.3 txhigh" || len(seg) != 4 || seg[0] != 1 {
		t.Errorf("got %s %q % x", hexPath, v, seg)
	}
	if got := repoPath("Output/fixture-txhigh"); got != dir {
		t.Errorf("repoPath %s", got)
	}
}
