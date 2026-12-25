package api

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// modelViewHits are CEAP's own check of a model page before it serves it: a page with no verdict against a baseline,
// a verdict with no baseline that does not say why, a chart with no recorded points behind it, and a model that lost
// to its baseline while its row reads as fine.
func modelViewHits(row *gen.ModelRow, v *gen.ModelView) []string {
	var hits []string
	name := derefText(v.Title)
	switch {
	case v.Verdict == nil || v.Verdict.State == nil:
		hits = append(hits, fmt.Sprintf("The model page of %q has no verdict against a baseline.", name))
	case *v.Verdict.State == gen.ModelViewVerdictStateNoBaseline && derefText(v.Verdict.Text) == "":
		hits = append(hits, fmt.Sprintf("The model page of %q has no baseline and does not say why.", name))
	}
	if c := v.Chart; c != nil && chartPoints(c) == 0 {
		hits = append(hits, fmt.Sprintf("The model page of %q draws a %s chart with no recorded points behind it.", name, derefText(c.Kind)))
	}
	if v.Verdict != nil && v.Verdict.State != nil && *v.Verdict.State == gen.ModelViewVerdictStateLoses && !rowShowsLoss(row) {
		hits = append(hits, fmt.Sprintf("The Models row of %q reads as %s although the model lost to its baseline.", name, row.Health.State))
	}
	if words := verdictWords(v); words != "" && !strings.Contains(row.Verdict, words) {
		hits = append(hits, fmt.Sprintf("The Models row of %q does not say how it does against its baseline (%s).", name, words))
	}
	if words := verdictWords(v); words != "" && !namesSource(row.Verdict) {
		hits = append(hits, fmt.Sprintf("The Models row of %q shows numbers (%s) without the model they come from.", name, words))
	}
	return hits
}

var modelSource = regexp.MustCompile(`(?i)\b(these numbers are from|live model|its newest model|model (version )?\d+)\b`)

// namesSource says whether a row's words name the model its numbers come from.
func namesSource(verdict string) bool { return modelSource.MatchString(verdict) }

// verdictWords is the measure sentence of a page's verdict against a baseline, "" when it has none.
func verdictWords(v *gen.ModelView) string {
	if v.Verdict == nil || v.Verdict.State == nil || v.Verdict.Baseline == nil {
		return ""
	}
	first, _, _ := strings.Cut(derefText(v.Verdict.Text), ". ")
	return strings.TrimSuffix(first, ".")
}

func chartPoints(c *gen.ModelViewChart) int {
	n := 0
	if c.Curve != nil {
		n += len(*c.Curve)
	}
	if c.Forecast != nil {
		n += len(*c.Forecast)
	}
	if c.Segments != nil {
		n += len(*c.Segments)
	}
	if c.Confusion != nil && c.Confusion.Counts != nil {
		n += len(*c.Confusion.Counts)
	}
	if c.Images != nil {
		n += len(*c.Images)
	}
	if c.Clips != nil {
		n += len(*c.Clips)
	}
	return n
}

// rowShowsLoss is whether a Models row carries a model's loss to its baseline as a state the list shows.
func rowShowsLoss(row *gen.ModelRow) bool {
	return row.VerdictState != nil && *row.VerdictState == gen.ModelRowVerdictStateLoses
}

// checkModelViews builds every listed model's page and records CEAP's check of each, so the Quality page names a
// model whose page or row reads wrong before anyone opens it.
func (s *Server) checkModelViews(ctx context.Context, rows []gen.ModelRow) []gen.ModelView {
	ctx = withBrainCache(ctx)
	views := inOrder(len(rows), func(i int) gen.ModelView { return s.buildModelView(ctx, &rows[i]) })
	for i := range rows {
		applyView(&rows[i], &views[i])
		s.recordModelViewCheck(ctx, &rows[i], &views[i])
	}
	return views
}

// applyView puts what a model's page found on its Models row: its kind, what it predicts for whom, its verdict
// against its baseline as a state and as the row's first words, and how many things use it.
func applyView(row *gen.ModelRow, v *gen.ModelView) {
	row.Kind = v.Kind
	if p := derefText(v.Predicts); p != "" && derefText(v.ForWhom) != "" {
		row.Purpose = optionalText(fmt.Sprintf("%s, for each of the %s", p, derefText(v.ForWhom)))
	}
	if v.Verdict != nil && v.Verdict.State != nil {
		state := gen.ModelRowVerdictState(*v.Verdict.State)
		row.VerdictState = &state
	}
	if words := verdictWords(v); words != "" && !strings.Contains(row.Verdict, words) {
		row.Verdict = words + ". " + row.Verdict
	}
	if v.UsedBy != nil {
		row.Used = ptrOf(len(*v.UsedBy))
	}
}

// recordModelViewCheck records the check of one model page under its family, where the Quality page shows it; a page
// that reads right clears its record.
func (s *Server) recordModelViewCheck(ctx context.Context, row *gen.ModelRow, v *gen.ModelView) {
	hits := modelViewHits(row, v)
	v.Checks = &hits
	family := derefText(row.Family)
	store := s.deps.Recipes.Store
	if store == nil || family == "" {
		return
	}
	id := "model-page-" + row.Ref
	var err error
	if len(hits) == 0 {
		err = store.DeletePageCheck(ctx, family, id)
	} else {
		err = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: "Model page", Hits: hits, At: s.deps.Now().UTC(), Kind: "surface"})
	}
	if err != nil {
		slog.WarnContext(ctx, "model page check not recorded", "model", row.Ref, "error", err)
	}
}
