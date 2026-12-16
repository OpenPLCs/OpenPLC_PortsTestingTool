package ptpanel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/stlink"
)

// Two UIDs with the same USB serial: word0 + word2 and word1's top 16 bits agree.
const (
	collideA = "000000011234000000000002"
	collideB = "000000021234FFFF00000001"
	uidOne   = "0039002A3133510737363432"
	uidTwo   = "004A00253133511237363432"
)

// useBoardMem points the memory at a fresh file for one test.
func useBoardMem(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "porttool_boards.json")
	old := BoardMemFile
	BoardMemFile = p
	forgetBoardMemory()
	t.Cleanup(func() { BoardMemFile = old; forgetBoardMemory() })
	return p
}

func TestCollisionFixture(t *testing.T) {
	if a, b := boardUSBSerial(collideA), boardUSBSerial(collideB); a == "" || a != b {
		t.Fatalf("the two test UIDs must share a USB serial: %q %q", a, b)
	}
	if boardUSBSerial(uidOne) == boardUSBSerial(uidTwo) {
		t.Fatal("uidOne and uidTwo must have different USB serials")
	}
}

// A board seen is written to the file and is there after a restart (reload).
func TestBoardMemoryPersistsAndReloads(t *testing.T) {
	p := useBoardMem(t)
	rememberBoard(uidOne, seenOnControl)
	rememberBoard(uidTwo, seenOnSTLink)
	rememberBoard(uidOne, seenOnSTLink) // already known: no change
	var f boardMemFile
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &f) != nil {
		t.Fatalf("the memory file is written and parses: %v %s", err, b)
	}
	if len(f.Boards) != 2 || f.Boards[uidOne].How != seenOnControl || f.Boards[uidTwo].How != seenOnSTLink || f.Boards[uidOne].First == "" {
		t.Fatalf("both boards with how and when they were first seen: %+v", f.Boards)
	}
	forgetBoardMemory() // as after a restart
	if got := rememberedFor(boardUSBSerial(uidTwo)); !reflect.DeepEqual(got, []string{uidTwo}) {
		t.Fatalf("after a reload the board is found by its USB serial: %v", got)
	}
}

// Lower case is the same UID; the simulated board and junk are not remembered.
func TestBoardMemoryIgnores(t *testing.T) {
	p := useBoardMem(t)
	rememberBoard(simboard.DefaultUID, seenOnControl)
	rememberBoard("", seenOnSTLink)
	rememberBoard("not-a-uid", seenOnSTLink)
	if _, err := os.Stat(p); err == nil {
		t.Fatal("nothing worth remembering: no file")
	}
	rememberBoard("0039002a3133510737363432", seenOnControl)
	if got := rememberedFor(boardUSBSerial(uidOne)); !reflect.DeepEqual(got, []string{uidOne}) {
		t.Fatalf("lower case is stored upper case: %v", got)
	}
}

func cdc(name, uid string) serialx.PortInfo {
	return serialx.PortInfo{Name: name, VID: "0483", PID: "5740", Serial: boardUSBSerial(uid), IsUSB: true}
}

// A board seen only on USB whose UID is remembered shows that UID.
func TestSeenUSBMatch(t *testing.T) {
	useBoardMem(t)
	rememberBoard(uidTwo, seenOnSTLink)
	rows := seenBoards(seenInput{Ports: []serialx.PortInfo{cdc("COM9", uidTwo)}, Remembered: rememberedFor})
	if len(rows) != 1 || rows[0].UID != uidTwo || !rows[0].Remembered || rows[0].USB != "COM9" {
		t.Fatalf("one row with the remembered UID: %+v", rows)
	}
}

// No remembered UID has its serial: the UID is unknown, the serial kept for the "?".
func TestSeenUSBNoMatch(t *testing.T) {
	useBoardMem(t)
	rememberBoard(uidOne, seenOnControl)
	rows := seenBoards(seenInput{Ports: []serialx.PortInfo{cdc("COM9", uidTwo)}, Remembered: rememberedFor})
	if len(rows) != 1 || rows[0].UID != "" || len(rows[0].Maybe) != 0 || rows[0].Serial != boardUSBSerial(uidTwo) {
		t.Fatalf("one row, UID unknown: %+v", rows)
	}
}

// Two remembered UIDs share the serial: both are named, neither is picked.
func TestSeenUSBCollision(t *testing.T) {
	useBoardMem(t)
	rememberBoard(collideB, seenOnControl)
	rememberBoard(collideA, seenOnSTLink)
	rows := seenBoards(seenInput{Ports: []serialx.PortInfo{cdc("COM9", collideA)}, Remembered: rememberedFor})
	if len(rows) != 1 || rows[0].UID != "" || !reflect.DeepEqual(rows[0].Maybe, []string{collideA, collideB}) {
		t.Fatalf("ambiguous: both UIDs, none chosen: %+v", rows)
	}
}

// One board is one row: the control-port board's probe and own USB join it;
// the reference board's USB, other USB devices and the simulated board are left out.
func TestSeenMerge(t *testing.T) {
	useBoardMem(t)
	rows := seenBoards(seenInput{
		CtlPort: "COM12", CtlUID: uidOne, RefUID: collideA,
		Probes: []stlink.Probe{{SN: "STB", Target: uidTwo}, {SN: "STA", Target: uidOne}, {SN: "STC"}},
		Ports: []serialx.PortInfo{cdc("COM5", uidOne), cdc("COM6", collideA), cdc("COM7", uidTwo),
			{Name: "COM3", VID: "0403", PID: "6001", Serial: "FT1234"}},
		Remembered: rememberedFor,
	})
	want := []seenRow{
		{UID: uidOne, Ctl: "COM12", SN: "STA", USB: "COM5", Serial: boardUSBSerial(uidOne)},
		{UID: uidTwo, SN: "STB", USB: "COM7", Serial: boardUSBSerial(uidTwo)},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows:\n got %+v\nwant %+v", rows, want)
	}
	sim := seenBoards(seenInput{CtlPort: "sim", CtlUID: simboard.DefaultUID, CtlSim: true,
		Probes: []stlink.Probe{{SN: "FAKE", Target: simboard.DefaultUID}}, Remembered: rememberedFor})
	if len(sim) != 0 {
		t.Fatalf("the simulated board is not listed: %+v", sim)
	}
}
