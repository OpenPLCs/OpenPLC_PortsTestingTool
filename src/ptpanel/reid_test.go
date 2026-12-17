package ptpanel

import "testing"

// The pt.id reply the new board gave on COM9 (2026-12-09, decision 223).
func TestIDOf(t *testing.T) {
	uid, fw := idOf([]string{"OK uid=0039002F3432510339393938 porttool=0.18.9 rx_errors=0 rx_dropped=0"})
	if uid != "0039002F3432510339393938" || fw != "0.18.9" {
		t.Errorf("idOf: %q %q", uid, fw)
	}
	if uid, _ := idOf([]string{"OK rtc.read init=0"}); uid != "" {
		t.Errorf("a line without uid= gave %q", uid)
	}
	if tail6("0039002F3432510339393938") != "…393938" {
		t.Error(tail6("0039002F3432510339393938"))
	}
}
