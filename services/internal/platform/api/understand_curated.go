package api

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/understand/analyst"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// curatedAnswers reads the curated answers CEAP computes for the analyst: today the for-hire share of a trip
// family's pickups by year, when the TLC for-hire records are loaded.
type curatedAnswers struct{ s *Server }

// names are the curated answers this family has; the brief lists them so the analyst names only these.
func (c curatedAnswers) names(ctx context.Context, family string) []analyst.CuratedAnswer {
	if _, _, ok := c.forHire(ctx, family); ok {
		return []analyst.CuratedAnswer{{Name: cube.CuratedForHire,
			Reads: "the for-hire share of yellow and for-hire pickups, first year against last year; up means for-hire took a larger share"}}
	}
	return nil
}

func (c curatedAnswers) forHire(ctx context.Context, family string) (cube.Plan, cube.Enriched, bool) {
	f, _, err := c.s.loadFamily(ctx, family)
	if err != nil {
		slog.WarnContext(ctx, "no curated answer: load the family", "family", family, "error", err)
		return cube.Plan{}, cube.Enriched{}, false
	}
	p, ok, err := c.s.storyMember(ctx, f)
	if err != nil || !ok || p.Shape != cube.ShapeTrip {
		return cube.Plan{}, cube.Enriched{}, false
	}
	enriched, _, err := c.s.askInputs(ctx, f)
	if err != nil {
		slog.WarnContext(ctx, "no curated answer: read the outside sources", "family", family, "error", err)
		return cube.Plan{}, cube.Enriched{}, false
	}
	e, ok := enriched[cube.SourceForHire]
	slog.InfoContext(ctx, "curated answer", "family", family, "found", ok, "ready", ok && e.Ready())
	return p, e, ok && e.Ready()
}

// ReadCurated reads the first and the last year of the for-hire share; ok is false for any other name or family.
func (c curatedAnswers) ReadCurated(ctx context.Context, family, name string) (analyst.Outcome, bool, error) {
	if name != cube.CuratedForHire {
		return analyst.Outcome{}, false, nil
	}
	p, e, ok := c.forHire(ctx, family)
	if !ok {
		return analyst.Outcome{}, false, nil
	}
	rows, err := c.s.athenaRows(ctx, cube.ForHireYearsSQL(p, e))
	if err != nil {
		return analyst.Outcome{}, false, err
	}
	if len(rows) < 2 {
		slog.WarnContext(ctx, "no curated answer: fewer than 2 years", "family", family, "rows", len(rows))
		return analyst.Outcome{}, false, nil
	}
	first, last := rows[0], rows[len(rows)-1]
	o := analyst.Outcome{Measure: "for_hire_share", Grain: analyst.GrainYear, FirstAt: first[0], LastAt: last[0], Words: "the for-hire share of pickups"}
	o.First, _ = strconv.ParseFloat(first[1], 64)
	o.Last, _ = strconv.ParseFloat(last[1], 64)
	o.FirstRows, _ = strconv.ParseInt(first[2], 10, 64)
	o.LastRows, _ = strconv.ParseInt(last[2], 10, 64)
	return o, true, nil
}
