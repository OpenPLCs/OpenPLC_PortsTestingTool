// Package ptspec is the port spec table: the only place a pass/fail number
// lives (decision 255 in $PROD/docs/tables/DECISIONS.md). Plans, card
// defaults and test programs name a key; the number, the comparison and the
// unit come from here. What each key means, where its number comes from and
// whether it is signed off: $PROD/docs/tables/PORT-SPECS.md.
//
// PortTool judges by port-specs.json beside the exe (file.go); the copy
// compiled in is the initial values, written out when the file is missing
// and by Reset. Until UseFile runs - tests, tools - the initial values are
// in use.
package ptspec

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"

	"PortTool/src/ptcheck"
)

//go:embed port-specs.json
var raw []byte

// Schema is the table format this build reads.
const Schema = 1

// Kind says what a spec is for.
const (
	// KindMetric is a number a board has to meet: the hardware engineer signs it.
	KindMetric = "metric"
	// KindConfirm only confirms a command took effect (mode=hold echoed,
	// the DI pattern equal to what was driven). Nothing to sign.
	KindConfirm = "confirm"
)

// Firmware names whose results are judged against a spec.
const (
	FirmwareFixture = "fixture" // the fixture firmware ($BOOT/TestCase/porttool)
	FirmwareUser    = "user"    // user-level firmware built with the board package (FixtureDemo)
)

// Status of a spec's number.
const (
	StatusDraft  = "draft"  // an engineering starting point, not signed yet
	StatusSigned = "signed" // the hardware engineer signed it (decision 44)
)

// Spec is one entry. Op, Min, Max, Value and Unit mean what they mean in a
// ptcheck.Check.
type Spec struct {
	Key      string     `json:"key"`
	Port     string     `json:"port"`
	Kind     string     `json:"kind"`
	Firmware []string   `json:"firmware"`
	Op       ptcheck.Op `json:"op"`
	Min      *float64   `json:"min,omitempty"`
	Max      *float64   `json:"max,omitempty"`
	Value    string     `json:"value,omitempty"`
	Unit     string     `json:"unit,omitempty"`
	Status   string     `json:"status"`
}

// Table is the whole file.
type Table struct {
	Schema  int    `json:"schema"`
	Version string `json:"version"`
	Note    string `json:"_note,omitempty"`
	Specs   []Spec `json:"specs"`
}

var (
	table Table
	byKey map[string]Spec
)

func init() {
	t, err := Parse(raw)
	if err != nil {
		// The file is compiled in; a bad one is a build that must not ship,
		// and TestEmbeddedTable says why before it gets that far.
		panic("ptspec: " + err.Error())
	}
	use(t)
}

var keyRE = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9_]+)+$`)

// Parse reads and validates a table.
func Parse(data []byte) (Table, error) {
	var t Table
	if err := json.Unmarshal(data, &t); err != nil {
		return Table{}, fmt.Errorf("reading the spec table: %w", err)
	}
	if t.Schema != Schema {
		return Table{}, fmt.Errorf("spec table schema is %d, this build reads %d", t.Schema, Schema)
	}
	if t.Version == "" {
		return Table{}, fmt.Errorf("spec table has no version")
	}
	seen := map[string]bool{}
	for _, s := range t.Specs {
		if !keyRE.MatchString(s.Key) {
			return Table{}, fmt.Errorf("spec key %q is not port.item[.field] in lower case", s.Key)
		}
		if seen[s.Key] {
			return Table{}, fmt.Errorf("spec %s is listed twice", s.Key)
		}
		seen[s.Key] = true
		if s.Port == "" {
			return Table{}, fmt.Errorf("spec %s names no port", s.Key)
		}
		if s.Kind != KindMetric && s.Kind != KindConfirm {
			return Table{}, fmt.Errorf("spec %s: kind %q is neither %s nor %s", s.Key, s.Kind, KindMetric, KindConfirm)
		}
		if len(s.Firmware) == 0 {
			return Table{}, fmt.Errorf("spec %s names no firmware it applies to", s.Key)
		}
		for _, f := range s.Firmware {
			if f != FirmwareFixture && f != FirmwareUser {
				return Table{}, fmt.Errorf("spec %s: firmware %q is neither %s nor %s", s.Key, f, FirmwareFixture, FirmwareUser)
			}
		}
		if s.Status != StatusDraft && s.Status != StatusSigned {
			return Table{}, fmt.Errorf("spec %s: status %q is neither %s nor %s", s.Key, s.Status, StatusDraft, StatusSigned)
		}
		switch s.Op {
		case ptcheck.OpRange, ptcheck.OpEq, ptcheck.OpNe, ptcheck.OpContains, ptcheck.OpCountZero:
		default:
			return Table{}, fmt.Errorf("spec %s: op %q is not one of range, eq, ne, contains, count_zero", s.Key, s.Op)
		}
		// The field name is the caller's; the key reads better in a message.
		if err := s.Check(s.Key).Validate(); err != nil {
			return Table{}, fmt.Errorf("spec %s: %w", s.Key, err)
		}
	}
	return t, nil
}

// Version is the compiled-in table's version, recorded in every report.
func Version() string { return table.Version }

// All is every spec in file order.
func All() []Spec { return append([]Spec(nil), table.Specs...) }

// Keys is every key, sorted.
func Keys() []string {
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Get is one spec.
func Get(key string) (Spec, bool) {
	s, ok := byKey[key]
	return s, ok
}

// Check is the spec applied to a field.
func (s Spec) Check(field string) ptcheck.Check {
	return ptcheck.Check{Field: field, Op: s.Op, Min: s.Min, Max: s.Max, Value: s.Value, Unit: s.Unit, Spec: s.Key}
}

// Limit is the single number of a one-sided spec, as text: the maximum of a
// range with only a maximum, the minimum of one with only a minimum, or the
// value of eq. It is what a card parameter's default is (decision 164). It
// panics on an unknown key or a spec with no single number: both are
// programming errors that TestLimitKeys catches.
func Limit(key string) string {
	s, ok := Get(key)
	if !ok {
		panic("ptspec: unknown key " + key)
	}
	switch {
	case s.Op == ptcheck.OpRange && s.Max != nil && s.Min == nil:
		return strconv.FormatFloat(*s.Max, 'f', -1, 64)
	case s.Op == ptcheck.OpRange && s.Min != nil && s.Max == nil:
		return strconv.FormatFloat(*s.Min, 'f', -1, 64)
	case s.Op == ptcheck.OpEq:
		return s.Value
	}
	panic("ptspec: " + key + " has no single number")
}

// analogKeys are the analog accuracy specs; one number for all of them
// (TestOneAnalogAccuracy), because the panel's wording quotes one.
var analogKeys = []string{"ain.read1.value", "ain.read2.value", "aout.out1.value", "aout.out2.value"}

// AnalogTolPct is the analog accuracy, % of full scale, as text: the bound of
// ain.read1.value. The page quotes it in its wording and marks the
// calibration table against it.
func AnalogTolPct() string {
	s, ok := Get(analogKeys[0])
	if !ok || s.Max == nil {
		panic("ptspec: " + analogKeys[0] + " has no bound")
	}
	return strconv.FormatFloat(*s.Max, 'f', -1, 64)
}

// Resolve fills a check that names a spec with the spec's comparison. A key
// the table does not have is refused, and so is a check that names a spec but
// writes a different number of its own: either way the check would not be
// judged by the table. A check already carrying exactly the spec's numbers
// (a resolved plan written back out and read again) is accepted; that a
// shipped plan writes no numbers at all is TestPlansWriteNoNumbers' business.
func Resolve(c *ptcheck.Check) error {
	if c.Spec == "" {
		return nil
	}
	s, ok := Get(c.Spec)
	if !ok {
		return fmt.Errorf("check on %q names spec %s, which the spec table (version %s) does not have", c.Field, c.Spec, Version())
	}
	if c.Op != "" || c.Min != nil || c.Max != nil || c.Value != "" || c.Unit != "" {
		if !sameNumbers(*c, s) {
			return fmt.Errorf("check on %q names spec %s and also writes its own op/value/min/max/unit; a check takes them from the spec table only", c.Field, c.Spec)
		}
	}
	r := s.Check(c.Field)
	r.Note, r.IfPresent = c.Note, c.IfPresent
	*c = r
	return nil
}

func sameNumbers(c ptcheck.Check, s Spec) bool {
	f := func(a, b *float64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	return c.Op == s.Op && c.Value == s.Value && c.Unit == s.Unit && f(c.Min, s.Min) && f(c.Max, s.Max)
}
