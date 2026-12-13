package stlinkusb

// stVID and the ST-Link product IDs this package knows: the V2, V2-1 and V3
// families. The bench probes are V3MINIE (0x3754). Non-ST-Link ST devices
// (0x5740 is a board's own USB CDC, 0x374A is a bridge) are not here.
const stVID = 0x0483

var stlinkPIDs = map[uint16]bool{
	0x3744: true, // V2
	0x3748: true, // V2-1
	0x374B: true, // V2-1 (newer)
	0x374D: true, // V2-1 (no mass storage)
	0x374E: true, // V3E
	0x374F: true, // V3 (2x VCP)
	0x3752: true, // V3 (no mass storage)
	0x3753: true, // V3 (dual VCP)
	0x3754: true, // V3MINIE
	0x3755: true, // V3 variant
	0x3757: true, // V3 variant
}

func isStlinkPID(pid uint16) bool { return stlinkPIDs[pid] }
