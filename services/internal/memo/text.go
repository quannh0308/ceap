package memo

import (
	"fmt"
	"strings"
)

func describeProblem(f Facts) string {
	s := fmt.Sprintf("%s: %s of %s examples.", f.Outcome, Tag(f.Base.Pin), Tag(f.Examples.Pin))
	if hi, lo, ok := extremes(f.Bands); ok {
		s += fmt.Sprintf(" In the band %q the rate is %s, against %s in the band %q.", hi.Label, Tag(hi.Rate.Pin), Tag(lo.Rate.Pin), lo.Label)
	}
	return s
}

func describeEvidence(f Facts) string {
	if len(f.Bands) == 0 {
		return "No chart: this model stores no rule bands."
	}
	return fmt.Sprintf("Rate per band of the simple rule, on %s training examples. Band rates are not calibrated chances.", Tag(f.Examples.Pin))
}

func buildCharts(f Facts) []Chart {
	if len(f.Bands) == 0 || f.BandsPin == "" {
		return nil
	}
	bars := make([]Bar, 0, len(f.Bands))
	for _, b := range f.Bands {
		bars = append(bars, Bar{Label: b.Label, Value: b.Rate.Value, Highlight: f.Action != nil && f.Action.Band != nil && f.Action.Band.Label == b.Label})
	}
	return []Chart{{Title: "Rate of " + lower(f.Noun) + " per rule band", Pin: f.BandsPin, Note: "Band rates on the training examples, not calibrated chances.", Bars: bars}}
}

func describeProposal(f Facts) string {
	var b strings.Builder
	if a := f.Action; a != nil {
		fmt.Fprintf(&b, "Start %q: it reaches %s %s.", a.Title, Tag(a.Treated.Pin), a.Unit)
		if a.Blocked != "" {
			b.WriteString(" It is blocked now: " + a.Blocked)
		}
	} else {
		b.WriteString("No action uses this model yet.")
	}
	b.WriteString(" " + describeDecider(f))
	return b.String()
}

func describeDecider(f Facts) string {
	gain := "a gain under the bar"
	if f.Gain != nil {
		gain = Tag(f.Gain.Pin) + " more"
	}
	if f.Decider == "rule" {
		return fmt.Sprintf("The simple rule decides the order, because the model %s finds %s %s than the rule, under the bar of a tenth more.", f.Model, gain, f.Noun)
	}
	return fmt.Sprintf("The model %s decides the order: it finds %s %s than the rule.", f.Model, gain, f.Noun)
}

func describeOutcome(f Facts, iv *Interval, nums []Number) string {
	switch {
	case iv != nil && iv.Kind == ReadoutKind:
		r := f.Readout
		return fmt.Sprintf("Uplift %s (95%% interval %s to %s) against the control group, %s to %s. This is the measured effect of the action.",
			Tag(r.Uplift.Pin), Tag(r.Low.Pin), Tag(r.High.Pin), r.From, r.To)
	case iv == nil:
		return "No expected outcome: no action reaches records now."
	}
	a := f.Action
	s := fmt.Sprintf("About %s %s expected, range about %s to %s.", Tag(nums[0].Pin), f.Noun, Tag(nums[1].Pin), Tag(nums[2].Pin))
	if iv.LikelyTooHigh != "" {
		s += " This is likely too high: " + iv.LikelyTooHigh + "."
	}
	s += fmt.Sprintf(" It is expected outcomes (%s %s times a chance of %s), not the effect of the action.", Tag(a.Treated.Pin), a.Unit, Tag(a.Chance.Pin))
	return s + fmt.Sprintf(" The range is a 95%% predictive interval: it adds the spread of %s records to the uncertainty of the rate.", Tag(a.Treated.Pin))
}

func listRisks(f Facts, iv *Interval) []string {
	out := append([]string{}, f.Risks...)
	if iv != nil && iv.LikelyTooHigh != "" {
		out = append(out, "Training-serving skew: "+iv.LikelyTooHigh+".")
	}
	if a := f.Action; a != nil && a.Treated.Value > 0 && a.Treated.Value < SmallSample {
		out = append(out, "Small sample: "+Tag(a.Treated.Pin)+" records.")
	}
	out = append(out, f.Trust...)
	out = append(out, "Model health is not monitored yet, so a change in the data does not show here.")
	return out
}

func describeAsk(f Facts) string {
	a := f.Action
	if a == nil {
		return "Decide whether an action should use this model. " + cmpOr(f.Asker, "A person") + " decides."
	}
	s := fmt.Sprintf("Approve %q for four weeks. %s decides: accept, edit or reject the proposal.", a.Title, cmpOr(f.Asker, "A person"))
	if a.Holdout {
		return s + " CEAP then shows the uplift against the control group next to this memo in the audit trail."
	}
	return s + " CEAP then shows the outcomes next to this memo in the audit trail. The action keeps no control group, so they show before and after, not the effect."
}

func describeSummary(f Facts, iv *Interval, nums []Number) string {
	switch {
	case iv != nil && iv.Kind == ReadoutKind:
		return fmt.Sprintf("%s: uplift %s against the control group.", f.Title, Tag(f.Readout.Uplift.Pin))
	case iv != nil:
		return fmt.Sprintf("%s: about %s %s expected in %s %s, range about %s to %s.", f.Title, Tag(nums[0].Pin), f.Noun, Tag(f.Action.Treated.Pin), f.Action.Unit, Tag(nums[1].Pin), Tag(nums[2].Pin))
	}
	return f.Title + ": no expected outcome yet."
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
