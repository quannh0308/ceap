package api

import (
	"context"
	"log/slog"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// selfIssues are what CEAP's own checks found wrong with CEAP's own work on a family: a finder that passed on this
// data and fails now, and a page that took too long to read. Each is CEAP's to fix.
func (s *Server) selfIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	var out []gen.QualityIssue
	card, ok, err := s.readModelFindings(ctx, f)
	if err != nil {
		slog.WarnContext(ctx, "read the findings card for quality failed", "family", f.ID, "error", err)
	}
	if ok {
		for i := range card.Regressions {
			g := &card.Regressions[i]
			sev := "medium"
			out = append(out, gen.QualityIssue{Id: "finder-regression-" + g.Finder, Label: findings.RegressionText(*g), Dataset: f.ID, Count: 1,
				Unit: "checks", FixBy: "ceap", Severity: &sev})
		}
	}
	out = append(out, s.askQuoteIssues(ctx, f)...)
	out = append(out, s.modelIssues(ctx, f)...)
	return append(out, s.slowPageIssues(ctx, f)...)
}
