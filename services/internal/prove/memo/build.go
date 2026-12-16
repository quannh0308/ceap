package memo

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

// Builder makes memos. Conv is the guarded client; nil keeps CEAP's own text.
type Builder struct {
	Pins  Pinner
	Conv  llm.Converser
	Model string
	Now   func() time.Time
}

// Build makes one memo version from pinned facts: six parts in order, the interval and the worded text.
func (b Builder) Build(ctx context.Context, f Facts) (Memo, error) {
	m := Memo{Title: f.Title, Source: f.Source, State: StateDraft, FrozenAt: b.Now().UTC(), Changed: []Change{}, Period: f.Period}
	m.Numbers = collectNumbers(f)
	iv, extra, err := b.buildInterval(ctx, f)
	if err != nil {
		return Memo{}, err
	}
	m.Interval, m.Numbers = iv, dedupe(append(m.Numbers, extra...))
	if m.Outcome, err = b.pinOutcome(ctx, f, iv, extra); err != nil {
		return Memo{}, err
	}
	m.Parts = []Part{
		{Key: "problem", Title: "Problem", Text: describeProblem(f)},
		{Key: "evidence", Title: "Evidence", Text: describeEvidence(f), Charts: buildCharts(f)},
		{Key: "proposal", Title: "Proposal", Text: describeProposal(f), Items: f.Limits},
		{Key: "outcome", Title: "Expected outcome", Text: describeOutcome(f, iv, extra)},
		{Key: "risks", Title: "Risks", Text: "", Items: listRisks(f, iv)},
		{Key: "ask", Title: "Ask", Text: describeAsk(f)},
	}
	draft := Words{Problem: m.Parts[0].Text, Summary: describeSummary(f, iv, extra)}
	words, by := AskWords(ctx, b.Conv, b.Model, draft, m.Numbers, labelsOf(f))
	m.Parts[0].Text, m.Summary, m.Words = words.Problem, words.Summary, by
	return m, nil
}

func labelsOf(f Facts) []string {
	out := []string{f.Outcome, f.Title}
	for _, band := range f.Bands {
		out = append(out, band.Label)
	}
	return out
}

func collectNumbers(f Facts) []Number {
	out := []Number{f.Base, f.Examples}
	if f.Gain != nil {
		out = append(out, *f.Gain)
	}
	if hi, lo, ok := extremes(f.Bands); ok {
		out = append(out, hi.Rate, lo.Rate)
		for _, n := range []*Number{hi.Positives, hi.Count} {
			if n != nil {
				out = append(out, *n)
			}
		}
	}
	if a := f.Action; a != nil {
		out = append(out, a.Treated, a.Chance)
	}
	if r := f.Readout; r != nil {
		out = append(out, r.Uplift, r.Low, r.High)
	}
	return dedupe(out)
}

func dedupe(in []Number) []Number {
	seen, out := map[string]bool{}, []Number{}
	for _, n := range in {
		if n.Pin != "" && !seen[n.Pin] {
			seen[n.Pin] = true
			out = append(out, n)
		}
	}
	return out
}

func extremes(bands []Band) (hi, lo Band, ok bool) {
	if len(bands) < 2 {
		return Band{}, Band{}, false
	}
	hi, lo = bands[0], bands[0]
	for _, b := range bands[1:] {
		if b.Rate.Value > hi.Rate.Value {
			hi = b
		}
		if b.Rate.Value < lo.Rate.Value {
			lo = b
		}
	}
	return hi, lo, hi.Label != lo.Label
}

func (b Builder) buildInterval(ctx context.Context, f Facts) (*Interval, []Number, error) {
	if r := f.Readout; r != nil {
		return &Interval{Kind: ReadoutKind, Mid: r.Uplift.Value, Low: r.Low.Value, High: r.High.Value, Pin: r.Uplift.Pin,
			Text: simulatedLead(r) + fmt.Sprintf("Uplift %s, 95%% interval %s to %s, against the control group.", r.Uplift.Text, r.Low.Text, r.High.Text)}, nil, nil
	}
	a := f.Action
	if a == nil || a.Blocked != "" || a.Treated.Value <= 0 {
		return nil, nil, nil
	}
	rate, formula := Rate{Fixed: a.Chance.Value}, "chance fixed at "+a.Chance.Text
	if a.Band != nil {
		rate = Rate{K: int64(math.Round(a.Band.Rate.Value * float64(a.Band.Examples))), N: a.Band.Examples}
		formula = fmt.Sprintf("rate from Beta(%d + 1, %d - %d + 1) of the band %q", rate.K, rate.N, rate.K, a.Band.Label)
	}
	mid, low, high := Predict(int64(a.Treated.Value), rate, Draws, Seed)
	inputs := []string{a.Treated.Pin, a.Chance.Pin}
	if a.Band != nil {
		inputs = append(inputs, bandPins(a.Band)...)
	}
	nums, err := b.pinInterval(ctx, f, "", inputs, formula, [3]float64{mid, low, high})
	if err != nil {
		return nil, nil, err
	}
	iv := &Interval{Kind: IntervalKind, Mid: mid, Low: low, High: high, Pin: nums[1].Pin}
	if a.Band == nil || KnownLimits[a.Band.Label] == "" {
		iv.Text = fmt.Sprintf("About %s %s in the %s %s, range about %s to %s.", nums[0].Text, f.Noun, a.Treated.Text, a.Unit, nums[1].Text, nums[2].Text)
		return iv, nums, nil
	}
	iv.LikelyTooHigh = KnownLimits[a.Band.Label]
	cautious, more, err := b.pinCautious(ctx, f, a)
	if err != nil {
		return nil, nil, err
	}
	iv.Cautious, nums = cautious, append(nums, more...)
	iv.Text = fmt.Sprintf("Likely too high. If the rate holds: about %s %s in the %s %s, range about %s to %s.", nums[0].Text, f.Noun, a.Treated.Text, a.Unit, nums[1].Text, nums[2].Text)
	if cautious != nil {
		iv.Text += fmt.Sprintf(" Cautious case: about %s, range about %s to %s.", more[1].Text, more[2].Text, more[3].Text)
	}
	return iv, nums, nil
}

func bandPins(band *Band) []string {
	out := []string{}
	for _, n := range []*Number{band.Positives, band.Count} {
		if n != nil {
			out = append(out, n.Pin)
		}
	}
	return out
}

// cautiousBand is the band with the highest rate other than the action's own: the rate the treated records get when the action's band is too high for them.
func cautiousBand(bands []Band, own string) *Band {
	var out *Band
	for i := range bands {
		if bands[i].Label != own && bands[i].Examples > 0 && (out == nil || bands[i].Rate.Value > out.Rate.Value) {
			out = &bands[i]
		}
	}
	return out
}

func (b Builder) pinCautious(ctx context.Context, f Facts, a *Action) (*Case, []Number, error) {
	band := cautiousBand(f.Bands, a.Band.Label)
	if band == nil {
		return nil, nil, nil
	}
	rate := Rate{K: int64(math.Round(band.Rate.Value * float64(band.Examples))), N: band.Examples}
	mid, low, high := Predict(int64(a.Treated.Value), rate, Draws, Seed)
	formula := fmt.Sprintf("rate from Beta(%d + 1, %d - %d + 1) of the band %q", rate.K, rate.N, rate.K, band.Label)
	nums, err := b.pinInterval(ctx, f, "cautious case: ", []string{a.Treated.Pin, band.Rate.Pin}, formula, [3]float64{mid, low, high})
	if err != nil {
		return nil, nil, err
	}
	return &Case{Band: band.Label, Rate: band.Rate, Mid: mid, Low: low, High: high}, append([]Number{band.Rate}, nums...), nil
}

// pinOutcome pins the expected outcome as one block: the value, its range, the records treated and the caveat, rounded as the memo shows them.
func (b Builder) pinOutcome(ctx context.Context, f Facts, iv *Interval, nums []Number) (string, error) {
	if iv == nil || iv.Kind != IntervalKind || len(nums) < 3 {
		return "", nil
	}
	note := "Range " + nums[1].Text + " to " + nums[2].Text + ", in the " + f.Action.Treated.Text + " " + f.Action.Unit
	if f.AsOf != "" {
		note += " " + f.AsOf
	}
	note += ". Expected outcomes, not the effect of the action."
	label := "expected " + f.Noun
	if iv.LikelyTooHigh != "" {
		label += ", if the rate holds"
		note = "Likely too high: " + iv.LikelyTooHigh + ". " + note
	}
	if c := iv.Cautious; c != nil && len(nums) >= 7 {
		note += " Cautious case, at the rate of the band \"" + c.Band + "\" (" + nums[3].Text + "): about " + nums[4].Text + ", range " + nums[5].Text + " to " + nums[6].Text + "."
	}
	inputs := []string{}
	for _, n := range nums {
		inputs = append(inputs, n.Pin)
	}
	p, err := b.Pins.DerivedNote(ctx, label, "the expected outcome with its range, records treated and caveat", append(inputs, f.Action.Treated.Pin), iv.Mid,
		map[string]string{"unit": UnitCount, "note": note})
	if err != nil {
		return "", fmt.Errorf("pin the memo outcome: %w", err)
	}
	return p.ID, nil
}

func (b Builder) pinInterval(ctx context.Context, f Facts, prefix string, inputs []string, formula string, v [3]float64) ([]Number, error) {
	specs := []struct{ label, formula string }{
		{prefix + "expected " + f.Noun, "treated × chance"},
		{prefix + "low end of the 95% predictive interval", fmt.Sprintf("2.5th percentile of %d draws (seed %d): binomial count of the treated records, %s", Draws, Seed, formula)},
		{prefix + "high end of the 95% predictive interval", fmt.Sprintf("97.5th percentile of %d draws (seed %d): binomial count of the treated records, %s", Draws, Seed, formula)},
	}
	out := make([]Number, 0, len(specs))
	for i, s := range specs {
		p, err := b.Pins.Derived(ctx, s.label, s.formula, inputs, v[i])
		if err != nil {
			return nil, fmt.Errorf("pin the memo interval: %w", err)
		}
		out = append(out, NewNumber(p, UnitCount))
	}
	return out, nil
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
