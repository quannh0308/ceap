package audit

import (
	"fmt"
	"slices"
	"time"
)

const (
	AfterReadout  = "readout"
	AfterOutcomes = "outcomes"
	AfterHealth   = "health"
	AfterNone     = "none"
	HealthDays    = 14
)

var modelVerbs = []string{"promote", "retire", "roll_back"}

// Uplift is a readout's uplift with its 95% interval, in rate points.
type Uplift struct {
	Abs, Low, High float64
	From, To       string
	Pin            string
	Simulated      bool `json:",omitempty"`
}

// Outcome is what CEAP knows, at read time, about what followed a decision.
type Outcome struct {
	Holdout  *Uplift
	Change   *Uplift
	Outcomes string
	Health   string
	Pins     []string
}

// After is the What happened after line of one entry.
type After struct {
	Kind string
	Text string
	Pins []string
}

// DescribeAfter words what followed a decision: a holdout readout, a before-and-after readout, the outcomes only, or model health.
func DescribeAfter(e Entry, o Outcome, now time.Time) After {
	switch {
	case slices.Contains(modelVerbs, e.Verb):
		return describeHealth(e, o, now)
	case o.Holdout != nil:
		return After{Kind: AfterReadout, Pins: pinsOf(o), Text: "Uplift " + describeUplift(o.Holdout) + " against the control group, " + o.Holdout.From + " to " + o.Holdout.To + "."}
	case o.Change != nil:
		return After{Kind: AfterReadout, Pins: pinsOf(o), Text: "Change " + describeUplift(o.Change) + ", " + o.Change.From + " to " + o.Change.To + ": before and after, not a test."}
	case o.Outcomes != "":
		return After{Kind: AfterOutcomes, Pins: pinsOf(o), Text: "Outcomes only: " + o.Outcomes + ". They cannot show the effect: the action keeps no control group."}
	}
	return After{Kind: AfterNone, Text: "Nothing yet. CEAP shows it here once it exists."}
}

func describeHealth(e Entry, o Outcome, now time.Time) After {
	due := e.At.AddDate(0, 0, HealthDays)
	switch {
	case now.Before(due):
		return After{Kind: AfterHealth, Text: "Model health 14 days after this shows on " + due.UTC().Format(time.DateOnly) + "."}
	case o.Health != "":
		return After{Kind: AfterHealth, Text: o.Health, Pins: o.Pins}
	}
	return After{Kind: AfterHealth, Text: "Not monitored yet: CEAP does not watch model health yet."}
}

func pinsOf(o Outcome) []string {
	out := slices.Clone(o.Pins)
	for _, u := range []*Uplift{o.Holdout, o.Change} {
		if u != nil && u.Pin != "" {
			out = append(out, u.Pin)
		}
	}
	return out
}

func describeUplift(u *Uplift) string {
	s := fmt.Sprintf("%+.1f points (95%% interval %+.1f to %+.1f points)", 100*u.Abs, 100*u.Low, 100*u.High)
	if u.Simulated {
		s += " on simulated answers (replayed, not real)"
	}
	return s
}
