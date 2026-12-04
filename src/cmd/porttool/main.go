// PortTool is the hardware engineer's panel for the OpenPLC Bridge terminals.
//
// One file, no install: double-click it and it opens a panel in the browser;
// give it a subcommand and it prints machine-readable output for a production
// sequence or a script. Both modes share this binary so the two can never
// disagree about what a reading means - see DECISIONS.md 7 and 8.
//
// Everything the panel shows comes from the board's own pt.caps reply. There
// is deliberately no list of ports in this program: adding one to the firmware
// is meant to be the only edit needed for it to appear on screen.
package main

import (
	"flag"
	"fmt"
	"os"

	"PortTool/src/ptpanel"
	"PortTool/src/serialx"
)

const version = "0.18.19"

var noOpen = flag.Bool("no-browser", false,
	"print the panel's address instead of opening a browser")

// testInstance and dataDir are for the automated tests only (decision 214); see
// usage(). A test instance stands beside a normal PortTool without joining its
// single-instance lock, listens on 127.0.0.1 only, refuses every real serial
// port and ST-Link, and must be given its own data directory.
var testInstance = flag.Bool("test-instance", false,
	"for the automated tests: a throwaway instance that joins no single-instance lock, listens on 127.0.0.1 only, refuses real ports and ST-Link, and needs its own --data-dir")
var dataDir = flag.String("data-dir", "",
	"keep the panel's state (stations.json etc.) in this folder instead of beside the exe")

func main() {
	flag.Usage = usage
	flag.Parse()

	if *dataDir != "" {
		_ = os.Setenv("PORTTOOL_DATA_DIR", *dataDir)
	}

	switch flag.Arg(0) {
	case "ports":
		os.Exit(cmdPorts())
	case "validate":
		os.Exit(cmdValidate(flag.Args()[1:]))
	case "run":
		os.Exit(cmdRun(flag.Args()[1:]))
	case "version":
		fmt.Printf("PortTool %s\n", version)
	case "":
		// No subcommand is the double-click case: open the panel.
		os.Exit(ptpanel.Serve(!*noOpen, version, *testInstance))
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\n\n", flag.Arg(0))
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `PortTool %s - hardware port test panel and production sequence

By hand:
  porttool                 open the panel in a browser
  porttool --no-browser    same, but only print the address
  porttool ports           list the serial ports on this machine

On a line:
  porttool validate PLAN   read a plan file without a board
  porttool run PLAN --port P [--sn S] [--json F] [--csv F]

  porttool version

For the automated tests only (not for normal use):
  porttool --test-instance --data-dir DIR
                           a throwaway instance beside a running PortTool: it
                           joins no single-instance lock, listens on 127.0.0.1
                           only, refuses every real serial port and ST-Link, and
                           needs its own --data-dir

The panel listens on every network interface (decision for LAN access), so
anyone on the same local network can open it and operate the board. There is no
login. On Windows the firewall asks once on first start; allow it on private
networks. Use it only on a network you trust.

`, version)
}

// cmdPorts exists mainly so somebody setting a board up can find out which COM
// number the adapter they just plugged in became, without opening the panel.
func cmdPorts() int {
	ports, err := serialx.List()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not list serial ports: %v\n", err)
		return 1
	}
	if len(ports) == 0 {
		fmt.Println("No serial ports found. Plug in the USB-RS232 adapter and try again.")
		return 1
	}
	for _, p := range ports {
		fmt.Println(p.Label())
	}
	return 0
}
