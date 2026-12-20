package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const sqlPinSK = "SQL"

// pinHome gives each headline number, the quality total and each action count of the data home its pin.
// A number a query makes gets a sql pin, the same pin the Pipeline page shows for it.
func (s *Server) pinHome(ctx context.Context, x home.Facts, out *gen.DataHome) error {
	if s.deps.Pins == nil {
		return nil
	}
	w, f := s.pinWriter(x.Family), x.Family
	in, err := s.sharedInput(ctx, x)
	if err != nil {
		return err
	}
	complete, issues, err := pipeline.SharedCounts(ctx, w, &in)
	if err != nil {
		return err
	}
	out.Quality.Total, out.Quality.TotalPin = &[]int{len(home.OpenIssues(x.Issues))}[0], &issues.Pin
	for i := range out.Headline {
		hl := &out.Headline[i]
		id, err := s.pinHeadline(ctx, w, x, in.RowPins, hl.Label, hl.Value, complete.Pin)
		if err != nil {
			return err
		}
		hl.Pin = &id
	}
	for i := range out.Actions {
		a := &out.Actions[i]
		id, err := s.pinActionCount(ctx, w, f, a.Title, derefText(a.Evidence), float64(a.Count))
		if err != nil {
			return err
		}
		a.EvidencePin = &id
	}
	return nil
}

func (s *Server) sharedInput(ctx context.Context, x home.Facts) (pipeline.Input, error) {
	in := pipeline.Input{Facts: x, Now: s.deps.Now()}
	var err error
	if in.RowPins, err = s.pinRows(ctx, s.pinWriter(x.Family), x.Family); err != nil {
		return in, err
	}
	if in.Brain, in.Learned, err = s.readBrainState(ctx, x.Family.ID); err != nil {
		return in, err
	}
	in.Runs = runsOf(x, in.Brain)
	return in, nil
}

// runsOf names the job runs CEAP keeps a time for; the other jobs run once per table version.
func runsOf(x home.Facts, b brain.State) map[string]pipeline.Run {
	out := map[string]pipeline.Run{}
	if b.LearnedAt != "" {
		out["brain"] = pipeline.Run{ID: cmpText(b.RunID == "", "learn run of "+b.LearnedAt, b.RunID)}
		if !b.StartedAt.IsZero() {
			out["brain"] = pipeline.Run{ID: out["brain"].ID, Started: b.StartedAt.UTC().Format("2006-01-02T15:04:05Z")}
		}
	}
	if r := x.Rollup; r != nil && r.BuiltAt != "" {
		out["rollup"] = pipeline.Run{ID: "product rollup of " + r.BuiltAt, Started: r.BuiltAt}
	}
	return out
}

func (s *Server) pinHeadline(ctx context.Context, w *pin.Writer, x home.Facts, rows map[string]string, label string, value float64, complete string) (string, error) {
	f := x.Family
	switch {
	case label == "complete":
		return complete, nil
	case label == "people" && x.Customers != nil:
		return s.pinCustomers(ctx, w, f, x.Customers)
	case label == "products" && x.Rollup != nil && x.Rollup.Table != "" && w.Runner != nil && s.deps.Home.Blobs != nil:
		return s.pinQuery(ctx, w, f, "products", `SELECT count(*) FROM "`+x.Rollup.Table+`"`)
	case label == "products" && x.Rollup != nil && x.Rollup.Table != "":
		p, err := w.Job(ctx, "products", "rollup", "product rollup of "+x.Rollup.BuiltAt, "products in the product rollup", familyReads(f),
			map[string]string{"family": f.ID, "unit": "count", "runStarted": x.Rollup.BuiltAt, "sql": `SELECT count(*) FROM "` + x.Rollup.Table + `"`}, value)
		return p.ID, err
	}
	if id, ok := rows[mainDataset(f)]; ok && id != "" {
		return id, nil
	}
	p, err := w.Job(ctx, label, "ingest", runOf(f), "rows of "+f.ID, familyReads(f), map[string]string{"family": f.ID, "unit": "count"}, value)
	return p.ID, err
}

func mainDataset(f home.Family) string { return f.ID }

// pinCustomers gives the people counts the pin of the one query that made them: a sql pin when the query
// passes the pin rules, else a job pin that keeps the SQL it ran.
func (s *Server) pinCustomers(ctx context.Context, w *pin.Writer, f home.Family, c *home.Customers) (string, error) {
	if c.Pin != "" {
		return c.Pin, nil
	}
	p, err := w.Job(ctx, "people counts", "home", runOf(f), "people counts of the customers query", familyReads(f),
		map[string]string{"family": f.ID, "unit": "count", "sql": c.SQL}, float64(c.People))
	return p.ID, err
}

// pinActionCount pins an action's count: a sql pin of its evidence query when that query gives the same count, counted once per
// family version; else a job pin that keeps the evidence.
func (s *Server) pinActionCount(ctx context.Context, w *pin.Writer, f home.Family, title, evidence string, value float64) (string, error) {
	params := map[string]string{"family": f.ID, "unit": "count"}
	if evidence != "" {
		params["evidence"] = evidence
	}
	if evidence != "" && pin.Check(evidence, w.Personal) == nil && w.Runner != nil && s.deps.Home.Blobs != nil {
		id, err := s.pinQuery(ctx, w, f, title, evidence)
		if err != nil {
			return "", err
		}
		if p, err := w.Read(ctx, id); err != nil || pin.Number(&p) == value {
			return id, err
		}
	}
	p, err := w.Job(ctx, title, "home", runOf(f), "count of the action "+title, familyReads(f), params, value)
	return p.ID, err
}

// pinQuery runs a count query once per family version and finds its sql pin again by a PINREF item.
func (s *Server) pinQuery(ctx context.Context, w *pin.Writer, f home.Family, label, sql string) (string, error) {
	sum := sha256.Sum256([]byte(runOf(f) + "\x00" + sql))
	key := "PINREF#" + hex.EncodeToString(sum[:16])
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, key, sqlPinSK)
	if err != nil || ok {
		return string(body), err
	}
	p, err := w.Run(ctx, label, sql, readsIn(f, sql))
	if errors.Is(err, pin.ErrRefused) {
		return "", fmt.Errorf("pin %s: %w", label, err)
	}
	if err != nil {
		return "", err
	}
	return p.ID, s.deps.Home.Blobs.PutBlob(ctx, key, sqlPinSK, []byte(p.ID), s.deps.Now().UTC())
}

func readsIn(f home.Family, sql string) []pin.Read {
	var out []pin.Read
	for _, m := range f.Members {
		if strings.Contains(sql, `"ds_`+m.Dataset+`"`) {
			out = append(out, pin.Read{Dataset: m.Dataset, Version: m.Version})
		}
	}
	return out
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
