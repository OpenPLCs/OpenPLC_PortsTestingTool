package ptpanel

import (
	"fmt"
	"regexp"
)

// LocalURL is the loopback address a panel prints when it starts. Its form is
// set here only: the tests that start a PortTool (TestCase/host/porttool_panel,
// TestCase/board/lineenv) read it back with LocalAddr.
func LocalURL(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/", port) }

var localAddrRe = regexp.MustCompile(`http://(127\.0\.0\.1:\d+)/`)

// LocalAddr finds that address, as "127.0.0.1:<port>", in what a PortTool printed.
func LocalAddr(out []byte) (string, bool) {
	m := localAddrRe.FindSubmatch(out)
	if m == nil {
		return "", false
	}
	return string(m[1]), true
}
