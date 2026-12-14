package ptitems

import (
	"slices"
	"strings"
	"testing"
)

// The required inputs the user-level test runs on every value (user
// 2026-12-14): each baud the board accepts on RS232, RS485 and CAN, and both
// ways the board can get its network address.
func TestSweptItems(t *testing.T) {
	want := map[string]string{"rs232.peer": "baud", "rs485.peer": "baud", "can.peer": "baud", "eth.xfer": "ip"}
	for _, it := range Catalogue {
		param, swept := want[it.ID]
		switch {
		case !swept && it.Sweep != nil:
			t.Errorf("%s sweeps %q; only %v do", it.ID, it.Sweep.Param, want)
		case swept && it.Sweep == nil:
			t.Errorf("%s does not sweep %s", it.ID, param)
		case swept && it.Sweep.Param != param:
			t.Errorf("%s sweeps %q, want %s", it.ID, it.Sweep.Param, param)
		case swept && !slices.Contains(it.Params, param):
			t.Errorf("%s sweeps %s, which is not one of its parameters %v", it.ID, param, it.Params)
		}
		delete(want, it.ID)
	}
	for id := range want {
		t.Errorf("%s is not in the catalogue", id)
	}
}

// The baud values are the ones the board states in pt.caps, so the list has
// one source and follows the firmware; the address is DHCP, then fixed.
func TestSweepValuesComeFromTheBoard(t *testing.T) {
	caps := goldenCaps(t)
	for id, want := range map[string]string{
		"rs232.peer": "9600,19200,38400,57600,115200,230400",
		"rs485.peer": "9600,19200,38400,57600,115200",
		"can.peer":   "125000,250000,500000,1000000",
		"eth.xfer":   "dhcp," + StaticIP,
		"temp.read":  "",
	} {
		it, ok := byID(id)
		if !ok {
			t.Fatalf("%s is not in the catalogue", id)
		}
		if got := strings.Join(it.SweepValues(caps), ","); got != want {
			t.Errorf("%s sweeps %q, want %q", id, got, want)
		}
	}
}

// A board that states no list for the parameter is not swept: the user-level
// test runs it once, as configured, rather than guessing values.
func TestNoListNoSweep(t *testing.T) {
	it, _ := byID("rs232.peer")
	caps := goldenCaps(t)
	for i := range caps.Ports {
		if caps.Ports[i].Name == "rs232" {
			delete(caps.Ports[i].Limits, "baud")
		}
	}
	if got := it.SweepValues(caps); got != nil {
		t.Errorf("no baud list in pt.caps, swept %v", got)
	}
}

func byID(id string) (Item, bool) {
	for _, it := range Catalogue {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}
