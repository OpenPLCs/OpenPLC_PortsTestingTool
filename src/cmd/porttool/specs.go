package main

// The port spec table PortTool judges by: port-specs.json beside the exe, its
// initial values compiled in (decision 255; user 2026-12-14).

import (
	"flag"
	"fmt"
	"os"

	"PortTool/src/ptitems"
	"PortTool/src/ptspec"
)

// loadSpecs makes port-specs.json beside the exe the table in use and takes
// the card defaults from it. A file that does not validate stops PortTool:
// judging by numbers other than the ones written there would be worse.
func loadSpecs() int {
	path, err := ptspec.DefaultPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "PortTool cannot find its own folder: %v\n", err)
		return 2
	}
	src, err := ptspec.UseFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "The pass limits file is not usable: %v\n\n"+
			"Fix it, or put the initial values back: delete %s, or run\n  PortTool specs --reset\n", err, path)
		return 2
	}
	if src.Note != "" {
		fmt.Fprintf(os.Stderr, "Using the built-in pass limits: %s\n", src.Note)
	}
	if src.Created {
		fmt.Fprintf(os.Stderr, "Wrote the initial pass limits to %s\n", path)
	}
	ptitems.ApplySpecs()
	return 0
}

func cmdSpecs(args []string) int {
	fs := flag.NewFlagSet("specs", flag.ContinueOnError)
	reset := fs.Bool("reset", false, "write the initial values back into port-specs.json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	path, err := ptspec.DefaultPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *reset {
		if err := ptspec.Reset(path); err != nil {
			fmt.Fprintf(os.Stderr, "could not write %s: %v\n", path, err)
			return 1
		}
		fmt.Printf("Wrote the initial pass limits to %s (version %s)\n", path, ptspec.Version())
		return 0
	}
	src, err := ptspec.UseFile(path)
	if err != nil {
		fmt.Printf("Not usable: %v\nPut the initial values back with: PortTool specs --reset\n", err)
		return 1
	}
	switch {
	case src.Note != "":
		fmt.Printf("Built-in pass limits, version %s (%s)\n", ptspec.Version(), src.Note)
	case src.Edited:
		fmt.Printf("%s\nversion %s, %d entries, EDITED (differs from the initial values, sha256 %s)\n", path, ptspec.Version(), len(ptspec.All()), src.Hash)
	default:
		fmt.Printf("%s\nversion %s, %d entries, the initial values\n", path, ptspec.Version(), len(ptspec.All()))
	}
	return 0
}
