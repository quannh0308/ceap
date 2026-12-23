package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/analyst"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func (s *Server) GetHypotheses(ctx context.Context, req gen.GetHypothesesRequestObject) (gen.GetHypothesesResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.Hypotheses{Id: f.ID, Items: []gen.Hypothesis{}}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok || s.deps.Home.Blobs == nil || s.deps.Readouts.Queries == nil {
		return gen.GetHypotheses200JSONResponse(out), err
	}
	out.Version = &p.Version
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return nil, err
	}
	runs := findings.RunsOf(byVersion[p.Version], findings.Ideas)
	if len(runs) == 0 || runs[0].State != "succeeded" {
		return gen.GetHypotheses200JSONResponse(out), nil
	}
	items, err := s.checkedIdeas(ctx, f, p, runs[0].RunID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		out.Items = append(out.Items, convertIdea(&items[i]))
		if items[i].Verdict == analyst.VerdictHeld && items[i].Novel {
			out.NovelHeld++
		}
	}
	return gen.GetHypotheses200JSONResponse(out), nil
}

// checkedIdeas reads a run's ideas and passes them through CEAP's own check under today's rules, so the list, its
// counts and the Ideas tested page read one set of verdicts; the hits are recorded under the family.
func (s *Server) checkedIdeas(ctx context.Context, f home.Family, p cube.Plan, runID string) ([]analyst.Result, error) {
	rows, err := s.deps.Readouts.Queries.RunQuery(ctx, hypothesesSQL(p.Dataset, p.Version, runID), nil)
	if err != nil {
		return nil, fmt.Errorf("read the ideas of %s v%d: %w", p.Dataset, p.Version, err)
	}
	items := readIdeas(rows)
	outcome := ""
	if len(f.Labels) > 0 {
		outcome = f.Labels[0].Column
	}
	hits := analyst.Recheck(items, outcome)
	var lines []string
	for i, why := range hits {
		lines = append(lines, fmt.Sprintf("The idea %q: %s.", items[i].Claim, why))
	}
	lines = append(lines, ideaLeaks(items)...)
	s.recordSurfaceCheck(ctx, f.ID, "ideas", "Ideas tested", lines)
	return items, nil
}

// ideaLeaks are the raw forms left in the words an idea shows after the wording passes.
func ideaLeaks(items []analyst.Result) []string {
	var out []string
	for i := range items {
		for _, line := range []string{items[i].Claim, items[i].Text, items[i].Reason} {
			for _, l := range plain.PageLeaks(line) {
				out = append(out, fmt.Sprintf("The idea %q shows a %s, %q.", items[i].Claim, l.Kind, l.Text))
			}
		}
	}
	return out
}

func hypothesesSQL(id string, version int, runID string) string {
	return fmt.Sprintf(`SELECT hypothesis_id, coalesce(claim, ''), coalesce(kind, ''), verdict, coalesce(text, ''), effect, min_effect, coalesce(reason, ''), coalesce(novel, false), coalesce(checks, '') FROM "ds_%s__hypotheses" WHERE _dataset_version = %d AND run_id = '%s' ORDER BY CASE verdict WHEN 'held' THEN 0 WHEN 'did_not_hold' THEN 1 WHEN 'repeat' THEN 2 ELSE 3 END, hypothesis_id LIMIT 12`,
		id, version, runID)
}

// readIdeas reads the stored ideas in the shape CEAP's own check reads, their checks included, worded for a page.
func readIdeas(rows []readout.Row) []analyst.Result {
	out := []analyst.Result{}
	for _, r := range rows {
		if len(r) < 10 || !gen.HypothesisVerdict(r[3]).Valid() {
			continue
		}
		h := analyst.Result{ID: r[0], Claim: sayIdea(r[1]), Kind: r[2], Verdict: r[3], Text: sayIdea(r[4]), Reason: analyst.SayFilters(r[7]), Novel: r[8] == "true"}
		h.Effect, _ = readNumber(r[5])
		h.MinEffect, _ = readNumber(r[6])
		if json.Unmarshal([]byte(r[9]), &h.Checks) != nil {
			h.Checks = nil
		}
		out = append(out, h)
	}
	return out
}

// sayIdea words an idea's claim or sentence: its codes, its filters and any raw name read as words.
func sayIdea(s string) string {
	return plain.Text(analyst.SayFilters(askceap.PlainCodes(s)))
}

func convertIdea(r *analyst.Result) gen.Hypothesis {
	h := gen.Hypothesis{Id: r.ID, Claim: r.Claim, Kind: gen.HypothesisKind(r.Kind), Verdict: gen.HypothesisVerdict(r.Verdict), Text: optionalText(r.Text), Reason: optionalText(r.Reason)}
	if !h.Kind.Valid() {
		h.Kind = gen.HypothesisKindCurated
	}
	if r.Effect != 0 || r.MinEffect != 0 {
		h.Effect, h.MinEffect = &r.Effect, &r.MinEffect
	}
	return h
}

// ideaRows are the checked ideas in the rows the Ideas tested page counts, so its counts are the checked list's.
func ideaRows(items []analyst.Result) []readout.Row {
	out := make([]readout.Row, 0, len(items))
	for i := range items {
		out = append(out, readout.Row{items[i].Verdict, items[i].Text, fmt.Sprint(items[i].Novel)})
	}
	return out
}
