package ptspec

// The table PortTool judges by is the port-specs.json beside the exe; the copy
// compiled into the program is its initial values (user 2026-12-14: 「exe 里
// 的那份用来恢复初始值，平时就是默认同路径的 json」). A missing file is written
// from the initial values; a file that does not validate stops PortTool with
// the reason instead of being replaced silently; Reset writes the initial
// values back.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// FileName is the table's name beside the exe.
const FileName = "port-specs.json"

// Source says where the table in use came from.
type Source struct {
	Path    string // the file read; "" when the initial values are in use
	Created bool   // the file was missing and has just been written
	Edited  bool   // the file's specs differ from the initial values
	// Stale is set when the file's table version is older than the compiled-in
	// initial values: an upgraded PortTool found the file a previous build left
	// behind (decision 258). The file is NOT replaced automatically (decision
	// 255); the panel offers to put the initial values back.
	Stale   bool
	Version string // the table version in use (the file's, or the initial values')
	Hash    string // first 8 hex digits of the file's SHA-256; "" for the initial values
	Note    string // why the initial values are in use although a file was wanted
}

var source Source

// InUse is where the table in use came from.
func InUse() Source { return source }

// DefaultPath is port-specs.json beside the running exe.
func DefaultPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), FileName), nil
}

// Initial is the compiled-in table, the bytes Reset writes.
func Initial() []byte { return append([]byte(nil), raw...) }

// UseFile makes path the table in use. A missing file is written from the
// initial values first; if it cannot be written the initial values are used
// and Source.Note says why. A file that is there but does not validate is an
// error and nothing changes.
func UseFile(path string) (Source, error) {
	data, err := os.ReadFile(path)
	created := false
	if errors.Is(err, os.ErrNotExist) {
		if werr := os.WriteFile(path, raw, 0o644); werr != nil {
			source = Source{Note: fmt.Sprintf("could not write %s: %v", path, werr)}
			return source, nil
		}
		data, err, created = raw, nil, true
	}
	if err != nil {
		return Source{}, fmt.Errorf("reading %s: %w", path, err)
	}
	t, err := Parse(data)
	if err != nil {
		return Source{}, fmt.Errorf("%s: %w", path, err)
	}
	use(t)
	sum := sha256.Sum256(data)
	init := initial()
	source = Source{
		Path:    path,
		Created: created,
		Edited:  !sameSpecs(t, init),
		// A file just written from the initial values is never stale. The
		// version format is YYYY-MM-DD[-x], so a plain string compare orders it.
		Stale:   !created && t.Version < init.Version,
		Version: t.Version,
		Hash:    hex.EncodeToString(sum[:])[:8],
	}
	return source, nil
}

// InitialVersion is the compiled-in table's version, the one Reset puts back.
func InitialVersion() string { return initial().Version }

// Reset writes the initial values to path and makes them the table in use.
func Reset(path string) error {
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return err
	}
	_, err := UseFile(path)
	return err
}

// Label is the table's version as reports and the panel show it, marked when
// the file in use differs from the initial values.
func Label() string {
	if source.Edited {
		return table.Version + " (edited, " + source.Hash + ")"
	}
	return table.Version
}

func use(t Table) {
	table = t
	byKey = make(map[string]Spec, len(t.Specs))
	for _, s := range t.Specs {
		byKey[s.Key] = s
	}
}

func initial() Table {
	t, _ := Parse(raw) // init has already proved it parses
	return t
}

// sameSpecs compares the version and every spec, not the bytes: re-indenting
// the file is not an edit.
func sameSpecs(a, b Table) bool {
	x, _ := json.Marshal(struct {
		V string
		S []Spec
	}{a.Version, a.Specs})
	y, _ := json.Marshal(struct {
		V string
		S []Spec
	}{b.Version, b.Specs})
	return string(x) == string(y)
}
