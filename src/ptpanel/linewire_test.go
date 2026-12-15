package ptpanel

import (
	"strings"
	"testing"
)

// The big screen waits at 「等接线」 until what the functional test needs is
// there: the RS485 and CAN adapters, and a KNX interface when the KNX exchange
// is ticked (user 2026-12-14).
func TestLineWiringNeedsKNXWhenTicked(t *testing.T) {
	off := false
	for _, c := range []struct {
		name string
		cfg  stageCfg
		want string
	}{
		{"default", stageCfg{}, "rs485,can,knx"},
		{"KNX port off", stageCfg{PortsOff: map[string]bool{"knx": true}}, "rs485,can"},
		{"KNX exchange unticked", stageCfg{Items: map[string]itemCfg{"knx.ext": {On: &off}}}, "rs485,can"},
		{"CAN off", stageCfg{PortsOff: map[string]bool{"can": true}}, "rs485,knx"},
	} {
		if got := strings.Join(c.cfg.lineWiring(false), ","); got != c.want {
			t.Errorf("%s: needs %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLineMissing(t *testing.T) {
	need := []string{"rs485", "can", "knx"}
	terms := map[string]any{"rs485": map[string]any{"ok": true}, "can": map[string]any{"ok": false}}
	if got := strings.Join(lineMissing(need, terms, false), ","); got != "can,knx" {
		t.Errorf("missing %s, want can,knx", got)
	}
	terms["can"] = map[string]any{"ok": true}
	if got := lineMissing(need, terms, true); len(got) != 0 {
		t.Errorf("everything there, missing %v", got)
	}
}
