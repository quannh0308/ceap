package memo

import (
	"fmt"
	"strings"
)

func describeProblem(f Facts) string {
	s := fmt.Sprintf("%s: %s of %s examples.", f.Outcome, Tag(f.Base.Pin), Tag(f.Examples.Pin))
	if hi, lo, ok := extremes(f.Bands); ok {
		s += fmt.Sprintf(" In the band %q the rate is %s", hi.Label, Tag(hi.Rate.Pin))
		if hi.Positives != nil && hi.Count != nil {
			s += fmt.Sprintf(" (%s of %s examples in the band)", Tag(hi.Positives.Pin), Tag(hi.Count.Pin))
		}
		s += fmt.Sprintf(", against %s in the band %q.", Tag(lo.Rate.Pin), lo.Label)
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
	return []Chart{{Title: "Rate per rule band: " + lower(f.Outcome), Pin: f.BandsPin, Note: "Band rates on the training examples, not calibrated chances.", Bars: bars}}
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
		return fmt.Sprintf("The simple rule decides the order, because the model %s finds %s %s than the rule (a relative gain), and the bar is %.0f%%.", f.Model, gain, f.Noun, 100*GainBar)
	}
	return fmt.Sprintf("The model %s decides the order: it finds %s %s than the rule (a relative gain).", f.Model, gain, f.Noun)
}

func describeOutcome(f Facts, iv *Interval, nums []Number) string {
	switch {
	case iv != nil && iv.Kind == ReadoutKind:
		r := f.Readout
		return simulatedLead(r) + fmt.Sprintf("Uplift %s (95%% interval %s to %s) against the control group, %s to %s. This is the measured effect of the action.",
			Tag(r.Uplift.Pin), Tag(r.Low.Pin), Tag(r.High.Pin), r.From, r.To)
	case iv == nil:
		return "No expected outcome: no action reaches records now."
	}
	a := f.Action
	where := fmt.Sprintf("in the %s %s", Tag(a.Treated.Pin), a.Unit)
	if f.AsOf != "" {
		where += " " + f.AsOf
	}
	main := fmt.Sprintf("about %s %s %s, range about %s to %s.", Tag(nums[0].Pin), f.Noun, where, Tag(nums[1].Pin), Tag(nums[2].Pin))
	s := "Expected: " + main
	if iv.LikelyTooHigh != "" {
		s = "This count is likely too high: " + iv.LikelyTooHigh + ". If the rate holds: " + main
		if c := iv.Cautious; c != nil && len(nums) >= 7 {
			s += fmt.Sprintf(" Cautious case, with the rate of the band %q (%s): about %s, range about %s to %s.", c.Band, Tag(nums[3].Pin), Tag(nums[4].Pin), Tag(nums[5].Pin), Tag(nums[6].Pin))
		}
	}
	s += fmt.Sprintf(" These are expected outcomes (%s %s times a chance of %s), not the effect of the action.", Tag(a.Treated.Pin), a.Unit, Tag(a.Chance.Pin))
	return s + fmt.Sprintf(" Each range is a 95%% predictive interval: it adds the spread of %s records to the uncertainty of the rate.", Tag(a.Treated.Pin))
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
	s := fmt.Sprintf("Approve %q for four weeks, or reject it. %s decides on this memo; the decision shows at its top and in the audit trail.", a.Title, cmpOr(f.Asker, "A person"))
	if a.Holdout {
		return s + " CEAP then shows the uplift against the control group next to this memo in the audit trail."
	}
	if a.Kind == "check" {
		s += fmt.Sprintf(" What it does: CEAP changes no order and contacts nobody. Your support team decides what to do with each of the %s watched %s, for example call the buyer before delivery.", Tag(a.Treated.Pin), a.Unit)
		s += fmt.Sprintf(" Cost: your team's time on %s %s; CEAP adds no send cost.", Tag(a.Treated.Pin), a.Unit)
		s += fmt.Sprintf(" At week four: count the %s that had the outcome (%s) and compare the count with the cases above.", a.Unit, lower(f.Outcome))
	}
	return s + " CEAP then shows the outcomes next to this memo in the audit trail. The action keeps no control group, so they show before and after, not the effect."
}

func describeSummary(f Facts, iv *Interval, nums []Number) string {
	switch {
	case iv != nil && iv.Kind == ReadoutKind:
		return simulatedLead(f.Readout) + fmt.Sprintf("Uplift %s against the control group.", Tag(f.Readout.Uplift.Pin))
	case iv != nil && iv.Cautious != nil && len(nums) >= 7:
		return fmt.Sprintf("Likely too high: about %s %s in the %s %s if the rate holds (range %s to %s); about %s in the cautious case.",
			Tag(nums[0].Pin), f.Noun, Tag(f.Action.Treated.Pin), f.Action.Unit, Tag(nums[1].Pin), Tag(nums[2].Pin), Tag(nums[4].Pin))
	case iv != nil:
		return fmt.Sprintf("About %s %s in the %s %s, range %s to %s.", Tag(nums[0].Pin), f.Noun, Tag(f.Action.Treated.Pin), f.Action.Unit, Tag(nums[1].Pin), Tag(nums[2].Pin))
	}
	return f.Title + ": no expected outcome yet."
}

func simulatedLead(r *Readout) string {
	if r != nil && r.Simulated {
		return "Simulated answers, replayed and not real: "
	}
	return ""
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
