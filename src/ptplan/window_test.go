package ptplan

import (
	"testing"
	"time"
)

func TestWarmupMeasureDefaults(t *testing.T) {
	var s Step // nothing set
	if s.Warmup() != DefaultWarmup || s.Measure() != DefaultMeasure {
		t.Errorf("defaults: warmup %v measure %v, want %v / %v", s.Warmup(), s.Measure(), DefaultWarmup, DefaultMeasure)
	}
	s = Step{WarmupS: 2, MeasureS: 0.5}
	if s.Warmup() != 2*time.Second || s.Measure() != 500*time.Millisecond {
		t.Errorf("set: warmup %v measure %v", s.Warmup(), s.Measure())
	}
}

func TestNegativeWindowRejected(t *testing.T) {
	// The window check runs before the "a PtSession needs checks" rule, so a
	// bare step is enough to exercise it.
	p := Plan{Schema: 1, Name: "x", LimitVersion: "t", Steps: []Step{{
		ID: "eth-down", Type: TypePtSession, Port: "eth", MeasureS: -1,
	}}}
	if err := p.Validate(); err == nil {
		t.Error("a negative measure_s must be rejected")
	}
}
