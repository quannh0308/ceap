package api

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func (s *Server) GetModelGaps(ctx context.Context, req gen.GetModelGapsRequestObject) (gen.GetModelGapsResponseObject, error) {
	outcome, family := splitRef(req.Name)
	out := gen.ModelGaps{Ref: req.Name, Name: outcome, State: "not_run", Note: gapsNote, Slices: []gen.GapSlice{}, Features: []gen.DriftImpact{}}
	var g *remedy.Gaps
	if s.deps.Health.Remedy != nil {
		var err error
		if g, err = s.deps.Health.Remedy.ReadGaps(ctx, req.Name); err != nil {
			return nil, err
		}
	}
	if g == nil {
		out.Verdict = "Slice error analysis has not run yet: it runs when the monitor flags drift or concept drift."
		return gen.GetModelGaps200JSONResponse(out), nil
	}
	run, err := s.sameRunHealth(ctx, req.Name, g)
	if err != nil {
		return nil, err
	}
	out.DataVersion, out.Replay, out.ModelVersion = &g.DataVersion, optional(health.ReplayWords(g.Replay)), &g.ModelVersion
	out.Source, out.Draws, out.Decider, out.Held = optional(g.Source), &g.Draws, optional(g.Decider), g.Held
	out.Examples, out.Positives, out.Checked, out.TooSmall = g.Examples, g.Positives, g.Slices-g.TooSmall, g.TooSmall
	if s.deps.Health.Remedy != nil {
		champion, _, err := s.deps.Health.Remedy.ReadPointer(ctx, req.Name)
		if err != nil {
			return nil, err
		}
		out.Champion = positive(champion)
	}
	if g.Examples > 0 {
		out.Scored = optional(scoredText(g, derefInt(out.Champion)))
	}
	w := s.pinWriter(home.Family{ID: family})
	if err := s.fillGaps(ctx, w, &out, g, run); err != nil {
		return nil, err
	}
	out.State, out.Verdict = gapsVerdict(g)
	if out.State == "not_run" {
		out.Reason = optional(emptyReason(g))
	}
	return gen.GetModelGaps200JSONResponse(out), nil
}

// sameRunHealth reads the health record the same monitor run wrote, for the tables it read and, on older slice records, what gave the chances.
func (s *Server) sameRunHealth(ctx context.Context, ref string, g *remedy.Gaps) (*health.Record, error) {
	records, err := s.readHealth(ctx, ref)
	if err != nil {
		return nil, err
	}
	for i := range records {
		if records[i].DataVersion == g.DataVersion {
			if g.Decider == "" {
				g.Decider = records[i].Decider
			}
			return &records[i], nil
		}
	}
	return nil, nil
}

// scoredText says whose chances the slices score and on which examples, and why they differ from the calibration on What CEAP learned.
func scoredText(g *remedy.Gaps, champion int) string {
	who := fmt.Sprintf("model version %d", g.ModelVersion)
	if g.Decider == brain.DeciderRule {
		who = fmt.Sprintf("the rule (its band rates, saved with version %d)", g.ModelVersion)
	}
	set := fmt.Sprintf("the %s of version %d", g.Source, g.ModelVersion)
	if g.TestFrom != "" && g.TestEnd != "" && g.Source == "test set" {
		set += fmt.Sprintf(" (labels from %s to %s)", g.TestFrom[:min(10, len(g.TestFrom))], g.TestEnd[:min(10, len(g.TestEnd))])
	}
	out := fmt.Sprintf("The slices score the chances of %s on %s, with the features of data version %d.", who, set, g.DataVersion)
	if strings.HasPrefix(g.Replay, "planted") {
		out += " The labels are real and the features carry the planted shift, so a slice the shift moved shows a large calibration gap. What CEAP learned shows each version's calibration on its own test set, without the shift."
	}
	if champion > 0 && champion != g.ModelVersion {
		out += fmt.Sprintf(" The champion now is version %d.", champion)
	}
	return out
}

// emptyReason says why the slice error analysis had no examples to score.
func emptyReason(g *remedy.Gaps) string {
	outcome, _ := splitRef(g.Ref)
	switch {
	case g.Reason != "":
		return g.Reason
	case strings.HasPrefix(outcome, "goal-"):
		return "A goal model's label joins several outcomes, and the monitor does not build goal examples yet."
	}
	return fmt.Sprintf("No labelled example falls in the test set of version %d, and no new labels arrived.", g.ModelVersion)
}

// held keeps the confirmed slices whose interval stays above 0 at the shown 3 decimals.
func held(g *remedy.Gaps) []remedy.Slice {
	return slices.DeleteFunc(slices.Clone(g.Confirmed), func(c remedy.Slice) bool { return c.Low < minLow })
}

func gapsVerdict(g *remedy.Gaps) (state, verdict string) {
	on := fmt.Sprintf("on %s %s examples of data version %d", formatCount(g.Examples), g.Source, g.DataVersion)
	if g.Examples == 0 {
		return "not_run", fmt.Sprintf("Not run: no labelled examples on data version %d.", g.DataVersion)
	}
	confirmed := held(g)
	if len(confirmed) == 0 {
		return "none", "No slice holds more error than its base rate explains, " + on + "."
	}
	top := confirmed[0]
	return "found", fmt.Sprintf("The error comes most from %s = %s, %s: excess log loss %.3f (%.3f to %.3f).", lowerFirst(health.LabelOf(top.Feature)), top.Value, on, top.ExcessB, top.Low, top.High)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]|0x20) + s[1:]
}

func formatCount(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (s *Server) gapsPin(ctx context.Context, w *pin.Writer, g *remedy.Gaps, reads []pin.Read, label, unit string, value float64) (string, error) {
	params := map[string]string{"ref": g.Ref, "dataVersion": strconv.Itoa(g.DataVersion), "unit": unit, "source": g.Source, "draws": strconv.Itoa(g.Draws)}
	if g.At != "" {
		params["runStarted"] = g.At
	}
	if g.Replay != "" {
		params["replay"] = g.Replay
	}
	output := fmt.Sprintf("%s, from the slice error analysis of %s %s examples, halves A and B (seed 7)", label, formatCount(g.Examples), g.Source)
	p, err := w.Job(ctx, label, monitorJobLabel, cmpText(g.RunID == "", "monitor run", g.RunID), output, reads, params, value)
	return p.ID, err
}

// minLow is the lowest lower bound the page calls confirmed: below it the interval shows as reaching 0.
const minLow = 0.0005

// sameExamples says whether two slices hold the same examples, so they show as one row; their bootstrap intervals differ by draw, so they are not compared.
func sameExamples(a, b *remedy.Slice) bool {
	return a.Examples == b.Examples && a.Positives == b.Positives && a.ExcessB == b.ExcessB && a.CalibrationGap == b.CalibrationGap
}

func (s *Server) fillGaps(ctx context.Context, w *pin.Writer, out *gen.ModelGaps, g *remedy.Gaps, run *health.Record) error {
	var reads []pin.Read
	if run != nil {
		reads = healthReads(run)
	}
	shown := []*remedy.Slice{}
	for i := range g.Confirmed {
		c := &g.Confirmed[i]
		if c.Low < minLow {
			continue
		}
		if j := slices.IndexFunc(shown, func(o *remedy.Slice) bool { return sameExamples(o, c) }); j >= 0 {
			also := append(derefStrings(out.Slices[j].Also), lowerFirst(health.LabelOf(c.Feature))+" = "+c.Value)
			out.Slices[j].Also = &also
			continue
		}
		id, err := s.gapsPin(ctx, w, g, reads, fmt.Sprintf("excess log loss of %s = %s on half B", lowerFirst(health.LabelOf(c.Feature)), c.Value), "score", c.ExcessB)
		if err != nil {
			return err
		}
		shown = append(shown, c)
		out.Slices = append(out.Slices, gen.GapSlice{Feature: c.Feature, Label: health.LabelOf(c.Feature), Value: c.Value, Examples: c.Examples, Positives: c.Positives, Auc: c.AUC,
			CalibrationGap: c.CalibrationGap, Excess: c.ExcessB, Low: c.Low, High: c.High, ErrorShare: c.ErrorShare, RowShare: c.RowShare, Pin: id})
	}
	for _, f := range g.Features {
		id, err := s.gapsPin(ctx, w, g, reads, fmt.Sprintf("drift impact of %s: weight in the model %.3f × PSI %.4f, as a share of all features above noise", lowerFirst(health.LabelOf(f.Feature)), f.Importance, f.PSI), "share", f.Impact)
		if err != nil {
			return err
		}
		out.Features = append(out.Features, gen.DriftImpact{Feature: f.Feature, Label: health.LabelOf(f.Feature), Psi: f.PSI, NullPsi: f.NullPSI, Importance: f.Importance, Impact: f.Impact, Pin: id})
	}
	return nil
}

func derefStrings(p *[]string) []string {
	if p == nil {
		return nil
	}
	return *p
}
