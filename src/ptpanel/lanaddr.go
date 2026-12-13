package ptpanel

// The panel listens on every interface so another computer on the same local
// network can open it and operate the board (the LAN-access decision; it
// reverses the loopback-only choice of decision 118). There is no login. These
// helpers gather the addresses to show a person - the loopback one and every
// LAN IPv4 of an up, non-loopback interface - so the address can be read off
// the screen as well as the console. The browser auto-open and the
// single-instance record keep using 127.0.0.1.
//
// The test instance (--test-instance, decision 214) keeps to 127.0.0.1 only and
// refuses every real serial port, ST-Link and KNX USB adapter: blockRealHardware
// sets the one guard in each package that reaches that hardware.

import (
	"fmt"
	"net"
	"sort"

	"PortTool/src/knxip"
	"PortTool/src/knxusb"
	"PortTool/src/serialx"
	"PortTool/src/stlink"
	"PortTool/src/stlinkusb"
)

// isTestInstance is set by Serve; the page reads it from /api/state and marks
// itself so a test instance is never mistaken for the real panel.
var isTestInstance bool

// panelAddrList is where this panel can be reached, filled in by Serve once it
// knows its port; servePage writes it into every page so the panel can show it.
var panelAddrList []string

// blockRealHardware turns on the refusal in every package the panel uses to
// reach bench hardware, so a test instance can touch none of it.
func blockRealHardware() {
	serialx.RefuseReal = true   // the control port, the USB companion port, a plan's serial peer, the CAN adapter
	stlink.RefuseReal = true    // flashing, reading the chip, listing probes (CLI)
	stlinkusb.RefuseReal = true // reading voltage/UID and blinking a probe over our own USB code
	knxusb.RefuseReal = true    // binding a KNX USB interface
	knxip.RefuseReal = true     // finding and tunnelling to a KNXnet/IP interface
}

// listenHost is the bind address: every interface for the real panel so the LAN
// can reach it, loopback only for a test instance.
func listenHost(testInstance bool) string {
	if testInstance {
		return "127.0.0.1"
	}
	return "0.0.0.0"
}

// lanIPv4s returns the IPv4 address of every up, non-loopback interface.
func lanIPv4s() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() {
				out = append(out, ip4.String())
			}
		}
	}
	sort.Strings(out)
	return out
}

// panelURLs is the loopback URL first, then one per LAN IPv4; the test instance
// stays loopback-only, so it gets just the first.
func panelURLs(port int, loopbackOnly bool) []string {
	urls := []string{LocalURL(port)}
	if loopbackOnly {
		return urls
	}
	for _, ip := range lanIPv4s() {
		urls = append(urls, fmt.Sprintf("http://%s:%d/", ip, port))
	}
	return urls
}
