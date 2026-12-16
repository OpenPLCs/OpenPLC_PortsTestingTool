package ptproto

import "strings"

// ID is what the fixture firmware answers to pt.id: the chip's unique ID
// (three words, %08X each), the fixture version, and which KNX TX circuit the
// image was built for.
type ID struct {
	UID     string
	Version string
	// KNXTx is the image's KNX TX variant: "" for the released circuit (the
	// reply says nothing), KNXTxIdleHigh for a build with KNX_TX_IDLE_HIGH=1
	// (the modified circuit with one more inverter after U12, PB14 idles high).
	// The version number is the same for both builds.
	KNXTx string
}

// KNXTxIdleHigh is the pt.id knx_tx= value of a KNX_TX_IDLE_HIGH=1 build.
const KNXTxIdleHigh = "idle_high"

// ParseID reads a pt.id reply line, "OK uid=<24 hex digits> porttool=<version>
// rx_errors=.. rx_dropped=.. [knx_tx=idle_high]". It is the one reader of that reply: the panel's
// pt.id look on the control port, re-identifying a connected board, the plan
// report, the board tests. Bytes before "OK " on the same line are skipped -
// residue on the board's line when a look opens the port mid-stream. The UID
// comes back in upper case; a line that is not a fixture pt.id reply (no 24-hex
// uid, no porttool= version) gives ok == false.
func ParseID(line string) (id ID, ok bool) {
	i := strings.Index(line, "OK uid=")
	if i < 0 {
		return ID{}, false
	}
	_, body := Classify(strings.TrimRight(line[i:], "\r\n"))
	f := Fields(body)
	uid, _ := Get(f, "uid")
	ver, hasVer := Get(f, "porttool")
	if !hasVer || ver == "" || !ValidUID(uid) {
		return ID{}, false
	}
	knx, _ := Get(f, "knx_tx")
	return ID{UID: strings.ToUpper(uid), Version: ver, KNXTx: knx}, true
}

// ValidUID says whether s is a chip UID as pt.id prints it: 24 hex digits.
func ValidUID(s string) bool {
	return len(s) == 24 && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

// FindID is the first pt.id reply among lines.
func FindID(lines []string) (ID, bool) {
	for _, l := range lines {
		if id, ok := ParseID(l); ok {
			return id, true
		}
	}
	return ID{}, false
}

// CapsVersion is the fixture version in the header line of a pt.caps reply,
// "OK porttool=<version> ports=.. lines=..": what adapter matching needs to
// recognise a fixture before the whole reply is in. ParseCaps reads the same
// header through it.
func CapsVersion(line string) (string, bool) {
	kind, body := Classify(strings.TrimRight(line, "\r\n"))
	if kind != LineOK {
		return "", false
	}
	f := Fields(body)
	if len(f) == 0 || f[0].Key != "porttool" || f[0].Value == "" {
		return "", false
	}
	return f[0].Value, true
}
