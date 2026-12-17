package api

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type remineRow = gen.RemineFamily

// RemineFamilies mines again, once, every family whose stored result was mined with other packs than it reads now.
func (s *Server) RemineFamilies(ctx context.Context, req gen.RemineFamiliesRequestObject) (gen.RemineFamiliesResponseObject, error) {
	dry := req.Body == nil || req.Body.DryRun
	rows, err := s.staleFamilies(ctx)
	if err != nil {
		return nil, err
	}
	out := gen.FamilyRemine{DryRun: dry, Families: rows}
	for i := range rows {
		out.TotalUsd += rows[i].EstimateUsd
	}
	out.TotalUsd = math.Round(out.TotalUsd*10_000) / 10_000
	if dry {
		return gen.RemineFamilies200JSONResponse(out), nil
	}
	for i := range rows {
		if err := s.startMining(ctx, rows[i].Id); err != nil && !errors.Is(err, business.ErrNoReadyVersion) {
			return nil, err
		}
		out.Started++
	}
	return gen.RemineFamilies200JSONResponse(out), nil
}

func (s *Server) staleFamilies(ctx context.Context) ([]remineRow, error) {
	out := []remineRow{}
	if s.deps.Catalog == nil {
		return out, nil
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	var mains []string
	for i := range datasets {
		if d := &datasets[i]; d.Status == dataset.StatusReady && d.Schema.Status == dataset.SchemaConfirmed {
			mains = append(mains, cmpMain(places, d.ID))
		}
	}
	slices.Sort(mains)
	for _, id := range slices.Compact(mains) {
		row, stale, err := s.staleFamily(ctx, id)
		if err != nil {
			return nil, err
		}
		if stale {
			out = append(out, row)
		}
	}
	return out, nil
}

func cmpMain(places map[string]home.Placement, id string) string {
	if p, ok := places[id]; ok && p.Main != "" {
		return p.Main
	}
	return id
}

func (s *Server) staleFamily(ctx context.Context, id string) (row remineRow, stale bool, err error) {
	stored, ok, err := s.readStored(ctx, id)
	if err != nil {
		return remineRow{}, false, err
	}
	active, err := s.activePacks(ctx, id)
	if err != nil {
		return remineRow{}, false, err
	}
	row = remineRow{Id: id, Mined: stored.Result.Packs, Active: packIDs(active)}
	if row.Mined == nil {
		row.Mined = []string{}
	}
	if ok && samePacks(stored.Result.Packs, row.Active) {
		return row, false, nil
	}
	src, err := s.groupSources(ctx, id)
	if err != nil {
		return remineRow{}, false, err
	}
	src.Packs = active
	g, err := business.LoadGroup(ctx, src, id)
	if errors.Is(err, business.ErrNoReadyVersion) {
		return row, false, nil
	}
	if err != nil {
		return remineRow{}, false, err
	}
	row.Tables, row.EstimateUsd = len(g.Tables), business.MineUSD(g)
	return row, true, nil
}
