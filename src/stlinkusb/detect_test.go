package stlinkusb

import (
	"bytes"
	"testing"
)

// shippedSample is a tiny stand-in fixture image: a vector table, the "porttool"
// marker the real image carries, then padding. Detection compares whole bytes, so
// the exact contents do not matter, only that the fakes mirror the real cases.
func shippedSample() []byte {
	img := make([]byte, 256)
	for i := range img {
		img[i] = 0xFF
	}
	copy(img, []byte{0x00, 0x80, 0x02, 0x24, 0x01, 0x01, 0x00, 0x08}) // SP + reset vector
	copy(img[64:], []byte("uid=%s porttool=0.18.19"))                 // the marker lives here
	return img
}

func TestClassifyFixture(t *testing.T) {
	shipped := shippedSample()
	erased := bytes.Repeat([]byte{0xFF}, len(shipped))

	// Another fixture build: same marker, different bytes elsewhere.
	otherVer := append([]byte(nil), shipped...)
	otherVer[0] = 0x10 // a different stack pointer, say
	copy(otherVer[64:], []byte("uid=%s porttool=0.18.03"))

	// Foreign firmware: no fixture marker anywhere.
	foreign := bytes.Repeat([]byte{0xAB}, len(shipped))

	cases := []struct {
		name    string
		powered bool
		chip    []byte
		want    FixtureClass
	}{
		{"unpowered beats everything", false, shipped, ClassUnpowered},
		{"blank erased flash", true, erased, ClassBlank},
		{"shipped exact match", true, shipped, ClassShipped},
		{"other fixture version", true, otherVer, ClassOtherVersion},
		{"foreign firmware", true, foreign, ClassOtherFirmware},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ClassifyFixture(c.powered, c.chip, shipped, FixtureSig)
			if got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
			if got.Usable() != (got == ClassShipped) {
				t.Fatalf("Usable() wrong for %s", got)
			}
		})
	}
}

// A chip whose shipped-length slice is all 0xFF reads as blank even though the
// marker would match a longer read: blank wins because nothing is programmed.
func TestClassifyBlankWinsOverMarker(t *testing.T) {
	shipped := shippedSample()
	chip := bytes.Repeat([]byte{0xFF}, len(shipped))
	if got := ClassifyFixture(true, chip, shipped, FixtureSig); got != ClassBlank {
		t.Fatalf("got %s, want blank", got)
	}
}

// Without a signature the classifier cannot tell other-version from foreign, so
// a non-matching chip is reported as foreign firmware (the conservative choice).
func TestClassifyNoSigFoldsToForeign(t *testing.T) {
	shipped := shippedSample()
	otherVer := append([]byte(nil), shipped...)
	otherVer[0] = 0x10
	if got := ClassifyFixture(true, otherVer, shipped, nil); got != ClassOtherFirmware {
		t.Fatalf("got %s, want other_firmware", got)
	}
}

func TestPrimarySegment(t *testing.T) {
	// :10 0000 00 <16 bytes> cc  at linear 0x0800: data at 0x08000000.
	hexImg := []byte(
		":020000040800F2\n" + // extended linear address 0x0800 -> upper 0x08000000
			":10000000008002240101000805010008070500081E\n" +
			":00000001FF\n")
	seg, err := PrimarySegment(hexImg, FlashBase, FlashSize)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x00, 0x80, 0x02, 0x24, 0x01, 0x01, 0x00, 0x08,
		0x05, 0x01, 0x00, 0x08, 0x07, 0x05, 0x00, 0x08}
	if !bytes.Equal(seg, want) {
		t.Fatalf("segment = % X, want % X", seg, want)
	}
}

// Gaps inside the image come back as 0xFF (erased), and records outside the main
// flash window are ignored.
func TestPrimarySegmentGapsAndOutside(t *testing.T) {
	hexImg := []byte(
		":020000040800F2\n" +
			":04000000DEADBEEFC4\n" + // 4 bytes at 0x08000000
			":020000041FF0EB\n" + // jump to 0x1FF00000 (option bytes area)
			":0400000012345678E8\n" + // outside the window: ignored
			":020000040800F2\n" +
			":040010008899AABB66\n" + // 4 bytes at 0x08000010, leaving a 12-byte gap
			":00000001FF\n")
	seg, err := PrimarySegment(hexImg, FlashBase, FlashSize)
	if err != nil {
		t.Fatal(err)
	}
	if len(seg) != 20 {
		t.Fatalf("len = %d, want 20", len(seg))
	}
	if !bytes.Equal(seg[:4], []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("head = % X", seg[:4])
	}
	for i := 4; i < 16; i++ {
		if seg[i] != 0xFF {
			t.Fatalf("gap byte %d = %02X, want FF", i, seg[i])
		}
	}
	if !bytes.Equal(seg[16:], []byte{0x88, 0x99, 0xAA, 0xBB}) {
		t.Fatalf("tail = % X", seg[16:])
	}
}

func TestVersionLess(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.18.3", "0.18.19", true},
		{"0.18.19", "0.18.3", false},
		{"0.18.19", "0.18.19", false},
		{"1.0", "0.19.9", false},
	}
	for _, c := range cases {
		if got := VersionLess(c.a, c.b); got != c.want {
			t.Fatalf("VersionLess(%q,%q)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}
