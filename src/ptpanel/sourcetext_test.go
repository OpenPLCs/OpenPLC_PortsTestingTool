package ptpanel

// No source file of this repository holds a control character other than tab,
// CR and LF. Editors and diffs show such a byte as nothing at all: library.js
// carried a literal U+0001 as a sentinel from 2026-10-22 until 2026-12-16
// without anyone seeing it. Write it as an escape ("\u0001") instead.
//
// This repository is walked, and nothing beyond it (the panel's web files are
// where it happened, but nothing about it is panel-specific): the root is the
// folder whose go.mod says "module PortTool", the walk never leaves it through
// a link or junction, and a folder with its own .git or go.mod below it is
// somebody else's tree and is skipped. Output/ and .git are not sources.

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

// portToolRoot is this repository's root: two levels up from this package,
// checked by its go.mod rather than assumed.
func portToolRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(mod)), "module PortTool") {
		t.Fatalf("%s is not the PortTool repository (no go.mod with module PortTool): %v", root, err)
	}
	return root
}

// ownTree says whether dir (below root) is another tree: a repository or Go
// module of its own.
func ownTree(dir string) bool {
	for _, n := range []string{".git", "go.mod"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	return false
}

func TestSourcesHaveNoControlCharacters(t *testing.T) {
	root := portToolRoot(t)
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return nil // a link or junction may point out of the repository
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "Output", "node_modules", ".vs":
				return filepath.SkipDir
			}
			if path != root && ownTree(path) {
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
