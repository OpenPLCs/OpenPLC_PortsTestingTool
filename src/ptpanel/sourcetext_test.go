package ptpanel

// No source file of this repository holds a control character other than tab,
// CR and LF. Editors and diffs show such a byte as nothing at all: library.js
// carried a literal U+0001 as a sentinel from 2026-10-22 until 2026-12-16
// without anyone seeing it. Write it as an escape ("\u0001") instead.
//
// The whole repository is walked from here (the panel's web files are where it
// happened, but nothing about it is panel-specific); Output/ and .git are not
// sources.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var sourceTextExt = map[string]bool{
	".go": true, ".js": true, ".mjs": true, ".html": true, ".css": true, ".json": true,
	".md": true, ".txt": true, ".sh": true, ".cmd": true, ".bat": true, ".py": true,
	".c": true, ".h": true, ".cpp": true, ".ino": true, ".mod": true, ".sum": true,
	".yml": true, ".yaml": true, ".toml": true, ".cs": true, ".repl": true,
}

func TestSourcesHaveNoControlCharacters(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "Output", "node_modules", ".vs":
				return filepath.SkipDir
			}
			return nil
		}
		if !sourceTextExt[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		line := 1
		for i, c := range b {
			if c == '\n' {
				line++
			}
			if (c < 0x20 && c != '\t' && c != '\r' && c != '\n') || c == 0x7f {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d: control character 0x%02X at byte %d; write it as an escape", filepath.ToSlash(rel), line, c, i)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d source files found under %s: the walk did not start at the repository root", checked, root)
	}
}
