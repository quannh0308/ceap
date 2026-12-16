package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// pinProducts gives each filter count of the Products page and its rows a job pin of the product rollup.
func (s *Server) pinProducts(ctx context.Context, f home.Family, r *home.Rollup, out *gen.DatasetProducts) error {
	if s.deps.Pins == nil || r == nil {
		return nil
	}
	w, pins := s.pinWriter(f), map[string]string{}
	params := func(sql string) map[string]string {
		return map[string]string{"family": f.ID, "unit": "count", "runStarted": r.BuiltAt, "sql": sql}
	}
	for _, c := range out.Filters {
		sql := fmt.Sprintf(`SELECT count(*) FROM %q`, r.Table)
		if c.Filter != "all" {
			sql += fmt.Sprintf(` WHERE contains(flags, '%s')`, c.Filter)
		}
		p, err := w.Job(ctx, "products: "+c.Filter, "rollup", "product rollup of "+r.BuiltAt, "products with the filter "+c.Filter, familyReads(f), params(sql), float64(c.Count))
		if err != nil {
			return err
		}
		pins[c.Filter] = p.ID
	}
	p, err := w.Job(ctx, "product rows", "rollup", "product rollup of "+r.BuiltAt, "one row per product, with its counts", familyReads(f), params(fmt.Sprintf(`SELECT * FROM %q`, r.Table)), float64(r.Rows))
	pins["rows"] = p.ID
	pm := gen.PinMap(pins)
	out.Pins = &pm
	return err
}

// pinCustomerPage gives every number of the Customers page the pin of the one query that made them.
func (s *Server) pinCustomerPage(ctx context.Context, f home.Family, c *home.Customers, out *gen.DatasetCustomers) error {
	if s.deps.Pins == nil {
		return nil
	}
	id, err := s.pinCustomers(ctx, s.pinWriter(f), f, c)
	if err != nil {
		return err
	}
	pins := gen.PinMap{"people": id, "repeat": id, "active90": id, "active180": id, "maxOrders": id, "contactable": id, "topRegion": id, "segments": id}
	out.Pins = &pins
	return nil
}

// pinFacts gives each mined fact a job pin of the mining run, with the SQL that found it.
func (s *Server) pinFacts(ctx context.Context, id string, out *gen.DatasetQuestions) error {
	if s.deps.Pins == nil || len(out.Questions) == 0 {
		return nil
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return nil
	}
	w, run := s.pinWriter(f), runOf(f)
	started := ""
	if out.MinedAt != nil {
		started = out.MinedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	for i := range out.Questions {
		q := &out.Questions[i]
		p, err := w.Job(ctx, q.Question, "mine", run, "fact: "+q.Finding, familyReads(f),
			map[string]string{"family": f.ID, "unit": "count", "sql": q.Sql, "runStarted": started}, float64(q.Support))
		if err != nil {
			return err
		}
		q.Pin = &p.ID
	}
	return nil
}

// pinReadout gives the uplift, its interval and the arm counts of a readout job pins of the readout query.
func (s *Server) pinReadout(ctx context.Context, programID string, out *gen.Readout) error {
	if s.deps.Pins == nil {
		return nil
	}
	w := s.pinWriter(home.Family{})
	run := programID + " " + out.Window.From + " to " + out.Window.To
	values := map[string]float64{"treated": float64(out.Arms.Treated.Outcomes), "treatedSuccesses": float64(out.Arms.Treated.Successes),
		"holdout": float64(out.Arms.Holdout.Outcomes), "holdoutSuccesses": float64(out.Arms.Holdout.Successes)}
	if out.Uplift != nil {
		values["uplift"] = out.Uplift.Abs
		if len(out.Uplift.Ci95) == 2 {
			values["upliftLow"], values["upliftHigh"] = out.Uplift.Ci95[0], out.Uplift.Ci95[1]
		}
	}
	pins := map[string]string{}
	for name, v := range values {
		label, output := name+" of "+programID, readoutWords[name]
		if out.Replayed && strings.HasPrefix(name, "uplift") {
			label, output = label+", on simulated answers", output+", on simulated answers (replayed, not real)"
		}
		p, err := w.Job(ctx, label, "readout", run, output, nil, map[string]string{"program": programID, "unit": "count"}, v)
		if err != nil {
			return err
		}
		pins[name] = p.ID
	}
	pm := gen.PinMap(pins)
	out.Pins = &pm
	return nil
}

var readoutWords = map[string]string{
	"treated": "treated records with an outcome", "treatedSuccesses": "treated records that had the outcome",
	"holdout": "control records with an outcome", "holdoutSuccesses": "control records that had the outcome",
	"uplift": "uplift against the control group", "upliftLow": "uplift, low end of the 95% interval", "upliftHigh": "uplift, high end of the 95% interval",
}
