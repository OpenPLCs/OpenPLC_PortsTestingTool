package ptproto

import "fmt"

// Age is the board's reply to pt.age read, "OK age state=paused secs=3600
// elapsed=612 rounds=3 fails=0 items=4 code=0": the aging task's state, its
// length and time done in seconds, rounds run and failed, and how many items
// it holds. The one reader of that reply, for the panel's fixture line and the
// line / aging board tests alike.
type Age struct {
	State                               string
	Secs, Elapsed, Rounds, Fails, Items int
}

// ParseAge finds the pt.age read reply among lines.
func ParseAge(lines []string) (Age, error) {
	for _, l := range lines {
		kind, body := Classify(l)
		if kind != LineOK {
			continue
		}
		f := Fields(body)
		state, ok := Get(f, "state")
		if !ok {
			continue
		}
		a := Age{State: state}
		for _, n := range []struct {
			key string
			to  *int
		}{{"secs", &a.Secs}, {"elapsed", &a.Elapsed}, {"rounds", &a.Rounds}, {"fails", &a.Fails}, {"items", &a.Items}} {
			v, ok := GetU32(f, n.key)
			if !ok && n.key != "items" {
				return Age{}, fmt.Errorf("pt.age read reply without %s=: %q", n.key, l)
			}
			*n.to = int(v)
		}
		return a, nil
	}
	return Age{}, fmt.Errorf("no pt.age read reply in %q", lines)
}
