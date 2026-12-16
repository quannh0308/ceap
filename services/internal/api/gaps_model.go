package api

import (
	"context"
	"fmt"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/health"
	"github.com/quannh0308/ceap/services/internal/home"
	"github.com/quannh0308/ceap/services/internal/pin"
	"github.com/quannh0308/ceap/services/internal/remedy"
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
	out.DataVersion, out.Replay, out.ModelVersion = &g.DataVersion, optional(g.Replay), &g.ModelVersion
	out.Source, out.Draws = optional(g.Source), &g.Draws
	out.Examples, out.Positives, out.Checked, out.TooSmall = g.Examples, g.Positives, g.Slices-g.TooSmall, g.TooSmall
	w := s.pinWriter(home.Family{ID: family})
	if err := s.fillGaps(ctx, w, &out, g); err != nil {
		return nil, err
	}
	out.State, out.Verdict = gapsVerdict(g)
	return gen.GetModelGaps200JSONResponse(out), nil
}

func gapsVerdict(g *remedy.Gaps) (state, verdict string) {
	on := fmt.Sprintf("on %s %s examples of data version %d", formatCount(g.Examples), g.Source, g.DataVersion)
	if len(g.Confirmed) == 0 {
		return "none", "No slice holds more error than its base rate explains, " + on + "."
	}
	top := g.Confirmed[0]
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

func (s *Server) gapsPin(ctx context.Context, w *pin.Writer, g *remedy.Gaps, label, unit string, value float64) (string, error) {
	params := map[string]string{"ref": g.Ref, "dataVersion": strconv.Itoa(g.DataVersion), "unit": unit, "source": g.Source, "draws": strconv.Itoa(g.Draws)}
	if g.Replay != "" {
		params["replay"] = g.Replay
	}
	output := fmt.Sprintf("slice error analysis on %d %s, halves A and B (seed 7)", g.Examples, g.Source)
	p, err := w.Job(ctx, label, monitorJobLabel, cmpText(g.RunID == "", "monitor run", g.RunID), output, nil, params, value)
	return p.ID, err
}

func (s *Server) fillGaps(ctx context.Context, w *pin.Writer, out *gen.ModelGaps, g *remedy.Gaps) error {
	for _, c := range g.Confirmed {
		id, err := s.gapsPin(ctx, w, g, fmt.Sprintf("excess log loss of %s = %s on half B", c.Feature, c.Value), "score", c.ExcessB)
		if err != nil {
			return err
		}
		out.Slices = append(out.Slices, gen.GapSlice{Feature: c.Feature, Label: health.LabelOf(c.Feature), Value: c.Value, Examples: c.Examples, Positives: c.Positives, Auc: c.AUC,
			CalibrationGap: c.CalibrationGap, Excess: c.ExcessB, Low: c.Low, High: c.High, ErrorShare: c.ErrorShare, RowShare: c.RowShare, Pin: id})
	}
	for _, f := range g.Features {
		id, err := s.gapsPin(ctx, w, g, "drift impact of "+f.Feature, "share", f.Impact)
		if err != nil {
			return err
		}
		out.Features = append(out.Features, gen.DriftImpact{Feature: f.Feature, Label: health.LabelOf(f.Feature), Psi: f.PSI, NullPsi: f.NullPSI, Importance: f.Importance, Impact: f.Impact, Pin: id})
	}
	return nil
}
