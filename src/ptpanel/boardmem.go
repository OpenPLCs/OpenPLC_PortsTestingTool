package ptpanel

// The boards PortTool has seen (decision 264, PORTTOOL-FLOW.md C.3.6 「连接区」
// 「记住见过的板子」): every UID a board answered pt.id with on a control port,
// and every chip UID an ST-Link read, kept in porttool_boards.json in the data
// directory beside the panel's other per-machine files (datadir.go). The R&D
// column's 「连着电脑的板子」 uses it to name a board it sees only on USB: the
// USB serial is computed from the UID and cannot be turned back into one, so
// each remembered UID's serial is compared instead (seenboards.go).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"PortTool/src/ptproto"
	"PortTool/src/simboard"
)

// How a board was seen.
const (
	seenOnControl = "control" // answered pt.id on a control port
	seenOnSTLink  = "stlink"  // its chip UID read through an ST-Link
)

// seenBoardRec is one remembered board.
type seenBoardRec struct {
	First string `json:"first"` // when it was first seen, RFC 3339
	How   string `json:"how"`   // seenOnControl or seenOnSTLink, the first way
}

type boardMemFile struct {
	Boards map[string]seenBoardRec `json:"boards"`
}

// boardMemory is the file's content, loaded once per path. Package level: the
// R&D panel and every line station's Server share one data directory.
type boardMemory struct {
	mu     sync.Mutex
	path   string // the file the map was loaded from
	boards map[string]seenBoardRec
}

var boardMem boardMemory

// BoardMemFile overrides where the memory is kept; tests set it.
var BoardMemFile string

func boardMemPath() string {
	if BoardMemFile != "" {
		return BoardMemFile
	}
	return filepath.Join(dataDir(), "porttool_boards.json")
}

// loadLocked reads the file when the path changed (or on first use). A file
// that does not parse counts as empty and is rewritten on the next new UID.
func (bm *boardMemory) loadLocked() {
	p := boardMemPath()
	if bm.boards != nil && bm.path == p {
		return
	}
	bm.path, bm.boards = p, map[string]seenBoardRec{}
	var f boardMemFile
	if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &f) == nil {
		for uid, r := range f.Boards {
			if u := strings.ToUpper(uid); ptproto.ValidUID(u) {
				bm.boards[u] = r
			}
		}
	}
}

// saveLocked writes the whole map through a temporary file, so a crash never
// leaves half a file.
func (bm *boardMemory) saveLocked() error {
	b, err := json.MarshalIndent(boardMemFile{Boards: bm.boards}, "", " ")
	if err != nil {
		return err
	}
	tmp := bm.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, bm.path)
}

// rememberBoard records uid as seen (how: seenOnControl / seenOnSTLink). Only a
// UID not seen before writes the file. The simulated board's built-in UID and
// anything not shaped like a UID are ignored.
func rememberBoard(uid, how string) {
	u := strings.ToUpper(strings.TrimSpace(uid))
	if !ptproto.ValidUID(u) || u == simboard.DefaultUID {
		return
	}
	bm := &boardMem
	bm.mu.Lock()
	defer bm.mu.Unlock()
	bm.loadLocked()
	if _, ok := bm.boards[u]; ok {
		return
	}
	bm.boards[u] = seenBoardRec{First: time.Now().Format(time.RFC3339), How: how}
	_ = bm.saveLocked() // a read-only folder only loses the memory, never the panel
}

// rememberedFor lists the remembered UIDs whose USB serial is serial, sorted:
// none, one, or several when two UIDs compute the same serial.
func rememberedFor(serial string) []string {
	if serial == "" {
		return nil
	}
	bm := &boardMem
	bm.mu.Lock()
	defer bm.mu.Unlock()
	bm.loadLocked()
	var out []string
	for uid := range bm.boards {
		if strings.EqualFold(boardUSBSerial(uid), serial) {
			out = append(out, uid)
		}
	}
	sort.Strings(out)
	return out
}

// forgetBoardMemory drops the loaded map, so the next use reads the file again
// (tests, after changing it underneath).
func forgetBoardMemory() {
	boardMem.mu.Lock()
	boardMem.boards = nil
	boardMem.mu.Unlock()
}
