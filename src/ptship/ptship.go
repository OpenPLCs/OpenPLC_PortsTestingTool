// Package ptship records what this PortTool build ships: the fixture firmware
// version compiled into the exe. It is the gate the identity plan step judges
// a board's reported fixture version against (decision 258).
//
// The gate used to be a spec table key (fw.id.porttool); it is not a port
// metric, and judging by the port-specs.json beside the exe meant an upgraded
// PortTool kept judging by the old file's version, so a new fixture failed
// identity (T4-10, 2026-12-15). PortTool's own knowledge of the fixture it
// ships with belongs in the exe, not in the spec table (decision 255), so it
// lives here as one compiled-in constant.
package ptship

// FixtureVersion is the fixture firmware version this PortTool ships with, the
// version a board running that fixture reports in pt.id (porttool=...). A plan
// check writes expect:"shipped_fixture" and ptplan fills the comparison from
// here, so the gate follows the PortTool build and never a stale file.
//
// It is kept the way the tool version is (a hand-maintained constant, like
// `version` in src/cmd/porttool/main.go): bump it together with the fixture.
// TestFixtureVersionMatchesTool keeps it equal to the tool version for plain
// `go build` and tests, and the delivery build (tools/ptbuild) refuses to pack
// unless it also equals the built fixture image's VERSION, so a third-number
// divergence is caught before anything ships.
const FixtureVersion = "0.19.2"
