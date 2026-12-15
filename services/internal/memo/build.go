package memo

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/llm"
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
	m := Memo{Title: f.Title, Source: f.Source, State: StateDraft, FrozenAt: b.Now().UTC(), Changed: []Change{}}
	m.Numbers = collectNumbers(f)
	iv, extra, err := b.buildInterval(ctx, f)
	if err != nil {
		return Memo{}, err
	}
	m.Interval, m.Numbers = iv, append(m.Numbers, extra...)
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
			Text: fmt.Sprintf("Uplift %s, 95%% interval %s to %s, against the control group.", r.Uplift.Text, r.Low.Text, r.High.Text)}, nil, nil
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
	nums, err := b.pinInterval(ctx, f, inputs, formula, [3]float64{mid, low, high})
	if err != nil {
		return nil, nil, err
	}
	iv := &Interval{Kind: IntervalKind, Mid: mid, Low: low, High: high, Pin: nums[1].Pin,
		Text: fmt.Sprintf("About %s %s expected, range about %s to %s.", nums[0].Text, f.Noun, nums[1].Text, nums[2].Text)}
	if a.Band != nil && KnownLimits[a.Band.Label] != "" {
		iv.LikelyTooHigh = KnownLimits[a.Band.Label]
		iv.Text += " Likely too high: " + iv.LikelyTooHigh + "."
	}
	return iv, nums, nil
}

func (b Builder) pinInterval(ctx context.Context, f Facts, inputs []string, formula string, v [3]float64) ([]Number, error) {
	specs := []struct{ label, formula string }{
		{"expected " + f.Noun, "treated × chance"},
		{"low end of the 95% predictive interval", fmt.Sprintf("2.5th percentile of %d draws (seed %d): binomial count of the treated records, %s", Draws, Seed, formula)},
		{"high end of the 95% predictive interval", fmt.Sprintf("97.5th percentile of %d draws (seed %d): binomial count of the treated records, %s", Draws, Seed, formula)},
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
