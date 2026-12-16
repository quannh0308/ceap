package autofill

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	Kind                 = "auto_fill"
	MethodLookup         = "lookup_same_key"
	DefaultMinConfidence = 0.9
	NoteBelowThreshold   = "below_threshold"
	NoteNoCandidates     = "no_candidates"
	NoteUnknownMethod    = "unknown_method"
)

func MinConfidenceOf(a program.Action) float64 {
	if a.MinConfidence == nil {
		return DefaultMinConfidence
	}
	return *a.MinConfidence
}

func (e *Estimator) EstimateGaps(ctx context.Context, run chooser.RunRef, a program.Action, gaps []chooser.Gap) (map[string]chooser.Estimate, error) {
	out := make(map[string]chooser.Estimate, len(gaps))
	e.minConfidence = MinConfidenceOf(a)
	if a.Method != MethodLookup {
		for _, g := range gaps {
			out[g.GapID] = chooser.Estimate{Note: NoteUnknownMethod}
		}
		e.fellThrough += len(gaps)
		return out, nil
	}
	byField := groupByField(gaps)
	fields := slices.Sorted(maps.Keys(byField))
	if err := e.checkColumns(ctx, run, append([]string{run.SubjectColumn}, fields...)...); err != nil {
		return nil, err
	}
	for _, field := range fields {
		if err := e.estimateField(ctx, run, field, byField[field], out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func groupByField(gaps []chooser.Gap) map[string][]chooser.Gap {
	out := map[string][]chooser.Gap{}
	for _, g := range gaps {
		out[g.Field] = append(out[g.Field], g)
	}
	return out
}

func (e *Estimator) estimateField(ctx context.Context, run chooser.RunRef, field string, gaps []chooser.Gap, out map[string]chooser.Estimate) error {
	check, err := e.CheckMasked(ctx, run, field, e.minConfidence)
	if err != nil {
		return err
	}
	e.checks = append(e.checks, check)
	if check.BlockedLowAccuracy {
		for _, g := range gaps {
			out[g.GapID] = chooser.Estimate{Note: NoteBlocked}
		}
		e.fellThrough += len(gaps)
		return nil
	}
	cands, err := e.lookupCandidates(ctx, run, field)
	if err != nil {
		return err
	}
	for _, g := range gaps {
		est := buildEstimate(cands[g.Subject], e.minConfidence)
		if !est.Applies {
			e.fellThrough++
		}
		out[g.GapID] = est
	}
	return nil
}

func buildEstimate(c Candidate, minConfidence float64) chooser.Estimate {
	if c.Total == 0 {
		return chooser.Estimate{Note: NoteNoCandidates}
	}
	score := ScoreCandidate(c)
	if score < minConfidence {
		return chooser.Estimate{Confidence: score, Note: NoteBelowThreshold}
	}
	return chooser.Estimate{Applies: true, Confidence: score, Value: c.TopValue, Source: fmt.Sprintf("%s:%d rows", MethodLookup, c.Total)}
}

func (e *Estimator) Summarize(props []chooser.Proposal) *chooser.AutofillSummary {
	if e.checks == nil && e.fellThrough == 0 {
		return nil
	}
	s := &chooser.AutofillSummary{MinConfidence: e.minConfidence, Fills: map[string]int{}, FellThrough: e.fellThrough, Masked: slices.Clone(e.checks)}
	var sum float64
	n := 0
	for i := range props {
		p := &props[i]
		if p.Kind != Kind || p.Confidence == nil {
			continue
		}
		s.Fills[p.Field]++
		sum += *p.Confidence
		n++
	}
	if n > 0 {
		s.MeanConfidence = math.Round(sum/float64(n)*scoreScale) / scoreScale
	}
	return s
}
