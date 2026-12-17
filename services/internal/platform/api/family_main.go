package api

import (
	"context"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// probeTimeout is how long one round of overlap probes may hold its reservation.
const probeTimeout = 15 * time.Minute

// familyMain is the main table of the family a table belongs to, the same placement the dataset list shows.
func (s *Server) familyMain(ctx context.Context, id string) (string, error) {
	if s.deps.Catalog == nil {
		return id, nil
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return "", err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return "", err
	}
	if p, ok := places[id]; ok {
		return p.Main, nil
	}
	return id, nil
}

// tableNoun is the row noun the data home gives a table, read from the tables of its family's mining result.
func (s *Server) tableNoun(ctx context.Context, d dataset.Dataset) string {
	main, err := s.familyMain(ctx, d.ID)
	if err != nil {
		return d.Schema.RowNoun
	}
	stored, _, err := s.readStored(ctx, main)
	if err != nil {
		return d.Schema.RowNoun
	}
	ids := []string{main}
	for _, r := range stored.Result.Reads {
		if r.Dataset != main {
			ids = append(ids, r.Dataset)
		}
	}
	t := business.Table{Dataset: d.ID, Key: d.Schema.EntityKey, Notes: &business.Notes{RowNoun: d.Schema.RowNoun}}
	return home.TableNoun(t, ids)
}

// probeGate reserves a family's link probes on the unit that owns its main table.
type probeGate struct {
	limits *org.Limiter
	unit   string
	now    func() time.Time
}

func (s *Server) probeGate(ctx context.Context, id string) probeGate {
	unit := ""
	if s.deps.Access != nil {
		unit, _ = s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "dataset", ID: id})
	}
	return probeGate{limits: s.deps.Limits, unit: unit, now: s.deps.Now}
}

func (g probeGate) ReserveProbes(ctx context.Context, usd float64) (string, error) {
	return g.limits.CheckStart(ctx, g.unit, org.KindGlue, usd, g.now().Add(probeTimeout))
}

func (g probeGate) SettleProbes(ctx context.Context, id string, usd float64) error {
	return g.limits.Settle(ctx, id, usd)
}
