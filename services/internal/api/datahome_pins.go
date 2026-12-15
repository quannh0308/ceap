package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/home"
	"github.com/quannh0308/ceap/services/internal/pin"
)

// pinHome gives each headline number and each action count of the data home its pin; a stage without pins keeps the numbers unpinned.
func (s *Server) pinHome(ctx context.Context, x home.Facts, out *gen.DataHome) error {
	if s.deps.Pins == nil {
		return nil
	}
	w, f := s.pinWriter(x.Family), x.Family
	reads := familyReads(f)
	for i := range out.Headline {
		hl := &out.Headline[i]
		job, output := headlineSource(f, x, hl.Label)
		unit := "count"
		if hl.Unit != nil {
			unit = *hl.Unit
		}
		p, err := w.Job(ctx, hl.Label, job, runOf(f), output, reads, map[string]string{"family": f.ID, "unit": unit}, hl.Value)
		if err != nil {
			return err
		}
		hl.Pin = &p.ID
	}
	for i := range out.Actions {
		a := &out.Actions[i]
		params := map[string]string{"family": f.ID}
		if a.Evidence != nil {
			params["evidence"] = *a.Evidence
		}
		p, err := w.Job(ctx, a.Title, "home", runOf(f), "action "+a.Id, reads, params, float64(a.Count))
		if err != nil {
			return err
		}
		a.EvidencePin = &p.ID
	}
	return nil
}

func headlineSource(f home.Family, x home.Facts, label string) (job, output string) {
	switch {
	case label == "people" && x.Customers != nil:
		return "home", "people (customers query)"
	case label == "products" && x.Rollup != nil:
		return "rollup", "products"
	case label == "complete":
		return "profile", "complete share"
	}
	return "ingest", "rows of " + f.ID
}

func familyReads(f home.Family) []pin.Read {
	out := make([]pin.Read, 0, len(f.Members))
	for _, m := range f.Members {
		out = append(out, pin.Read{Dataset: m.Dataset, Version: m.Version})
	}
	return out
}

func runOf(f home.Family) string {
	out := ""
	for i, m := range f.Members {
		if i > 0 {
			out += ","
		}
		out += fmt.Sprintf("%s@%d", m.Dataset, m.Version)
	}
	return out
}
