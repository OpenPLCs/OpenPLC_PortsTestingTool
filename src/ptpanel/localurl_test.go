package ptpanel

import "testing"

// What the panel prints is what the tests that start it read back.
func TestLocalAddrReadsLocalURL(t *testing.T) {
	out := []byte("PortTool 0.18.19\r\nopen " + LocalURL(65432) + " in a browser\r\n")
	if a, ok := LocalAddr(out); !ok || a != "127.0.0.1:65432" {
		t.Fatalf("LocalAddr = %q %v", a, ok)
	}
	if _, ok := LocalAddr([]byte("starting")); ok {
		t.Error("an address read from output without one")
	}
}
