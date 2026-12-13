package ptpanel

// The test instance (--test-instance, decision 214) and the LAN-open listener
// (the LAN-access decision) are proved here without running Serve, which blocks:
// the pieces Serve wires are unit-tested directly.

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"PortTool/src/knxip"
	"PortTool/src/knxusb"
	"PortTool/src/serialx"
	"PortTool/src/simboard"
	"PortTool/src/stlink"
)

// blockRealHardware turns on the refusal in three packages; a test must put them
// back so a later test opens normally.
func restoreHardware(t *testing.T) {
	t.Cleanup(func() {
		serialx.RefuseReal = false
		stlink.RefuseReal = false
		knxusb.RefuseReal = false
		knxip.RefuseReal = false
	})
}

// A test instance refuses every real serial port, ST-Link and KNX USB adapter,
// but a tcp: board still opens (it never reaches serialx.Open). The sim board is
// not exercised here because it needs the built sim binary; tcp proves the same
// bypass, since both skip serialx (decision 214).
func TestTestInstanceRefusesRealOpensTCP(t *testing.T) {
	restoreHardware(t)
	blockRealHardware()

	if _, err := serialx.Open("COM3", serialx.DefaultBaud); !errors.Is(err, serialx.ErrTestInstance) {
		t.Fatalf("a real serial port must be refused, got %v", err)
	}
	if _, err := stlink.Find(); err == nil {
		t.Fatal("ST-Link must be refused in the test instance")
	}
	if _, err := knxusb.OpenHID("whatever"); err == nil {
		t.Fatal("a KNX USB adapter must be refused in the test instance")
	}
	if _, err := knxip.Dial("127.0.0.1", "x"); err == nil {
		t.Fatal("a KNXnet/IP interface must be refused in the test instance")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	c, err := simboard.OpenPort("tcp:"+ln.Addr().String(), serialx.DefaultBaud)
	if err != nil {
		t.Fatalf("a tcp board must still open in the test instance: %v", err)
	}
	_ = c.Close()
}

// The normal listener binds every interface (so the LAN can reach it); the test
// instance binds loopback only (the LAN-access decision, decision 214).
func TestListenHost(t *testing.T) {
	if got := listenHost(false); got != "0.0.0.0" {
		t.Fatalf("the normal panel must not be loopback-only, got %q", got)
	}
	if got := listenHost(true); got != "127.0.0.1" {
		t.Fatalf("the test instance must be loopback-only, got %q", got)
	}
}

// The address list is the loopback one plus every LAN IPv4 from the interfaces;
// a test instance gets only the loopback one.
func TestPanelURLs(t *testing.T) {
	loop := panelURLs(65432, true)
	if len(loop) != 1 || loop[0] != "http://127.0.0.1:65432/" {
		t.Fatalf("a test instance is loopback-only, got %v", loop)
	}
	all := panelURLs(65432, false)
	if len(all) != 1+len(lanIPv4s()) {
		t.Fatalf("the normal address list is loopback plus the interfaces: got %d, interfaces %d", len(all), len(lanIPv4s()))
	}
	if all[0] != "http://127.0.0.1:65432/" {
		t.Fatalf("the first address is the loopback one, got %q", all[0])
	}
	for _, u := range all[1:] {
		if strings.Contains(u, "127.0.0.1") {
			t.Fatalf("a LAN address must not be loopback, got %q", u)
		}
	}
}

// A test instance refuses to start without its own data directory, so it can
// never write a person's stations.json (decision 214). hasOwnDataDir is the
// guard Serve checks.
func TestTestInstanceNeedsDataDir(t *testing.T) {
	old, had := os.LookupEnv("PORTTOOL_DATA_DIR")
	t.Cleanup(func() {
		if had {
			os.Setenv("PORTTOOL_DATA_DIR", old)
		} else {
			os.Unsetenv("PORTTOOL_DATA_DIR")
		}
	})
	os.Unsetenv("PORTTOOL_DATA_DIR")
	if hasOwnDataDir() {
		t.Fatal("without PORTTOOL_DATA_DIR a test instance must not believe it has its own data dir")
	}
	os.Setenv("PORTTOOL_DATA_DIR", t.TempDir())
	if !hasOwnDataDir() {
		t.Fatal("with PORTTOOL_DATA_DIR set the test instance has its own data dir")
	}
}
