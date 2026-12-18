package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type remineRow = gen.RemineFamily

const (
	remineKey = "REMINE#STAGE"
	remineSK  = "LATEST"
)

// RemineLater checks the families in the background, so a stage with many families never waits on the HTTP limit.
type RemineLater interface {
	RemineLater(ctx context.Context, dryRun bool) error
}

// RemineEvent asks the background run to check the families and, unless dryRun, to mine the stale ones.
type RemineEvent struct {
	DryRun bool `json:"dryRun"`
}

// RemineFamilies mines again, once, every family whose stored result was mined with other packs than it reads now.
func (s *Server) RemineFamilies(ctx context.Context, req gen.RemineFamiliesRequestObject) (gen.RemineFamiliesResponseObject, error) {
	dry := req.Body == nil || req.Body.DryRun
	later, ok := s.deps.Miner.(RemineLater)
	if !ok || s.deps.Home.Blobs == nil {
		out, err := s.remine(ctx, dry)
		return gen.RemineFamilies200JSONResponse(out), err
	}
	last, err := s.readRemine(ctx)
	if err != nil {
		return nil, err
	}
	last.State = gen.FamilyRemineStateRunning
	if err := s.writeRemine(ctx, last); err != nil {
		return nil, err
	}
	if err := later.RemineLater(ctx, dry); err != nil {
		return nil, err
	}
	return gen.RemineFamilies200JSONResponse(last), nil
}

// RemineNow is the background run of RemineFamilies: it lists the stale families with their estimate and stores the result.
func (s *Server) RemineNow(ctx context.Context, e RemineEvent) error {
	out, err := s.remine(ctx, e.DryRun)
	if err != nil {
		return err
	}
	return s.writeRemine(ctx, out)
}

func (s *Server) remine(ctx context.Context, dry bool) (gen.FamilyRemine, error) {
	rows, err := s.staleFamilies(ctx)
	if err != nil {
		return gen.FamilyRemine{}, err
	}
	at := s.deps.Now().UTC()
	out := gen.FamilyRemine{DryRun: dry, Families: rows, State: gen.FamilyRemineStateDone, CheckedAt: &at}
	for i := range rows {
		out.TotalUsd += rows[i].EstimateUsd
	}
	out.TotalUsd = math.Round(out.TotalUsd*10_000) / 10_000
	if dry {
		return out, nil
	}
	for i := range rows {
		if err := s.startMining(ctx, rows[i].Id); err != nil && !errors.Is(err, business.ErrNoReadyVersion) {
			return gen.FamilyRemine{}, err
		}
		out.Started++
	}
	return out, nil
}

func (s *Server) readRemine(ctx context.Context) (gen.FamilyRemine, error) {
	out := gen.FamilyRemine{DryRun: true, Families: []remineRow{}, State: gen.FamilyRemineStateDone}
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, remineKey, remineSK)
	if err != nil || !ok {
		return out, err
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return gen.FamilyRemine{}, fmt.Errorf("decode the re-mine report: %w", err)
	}
	return out, nil
}

func (s *Server) writeRemine(ctx context.Context, r gen.FamilyRemine) error {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.deps.Home.Blobs.PutBlob(ctx, remineKey, remineSK, body, s.deps.Now().UTC().Add(time.Second))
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
			mains = append(mains, mainOf(places, d.ID))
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

func mainOf(places map[string]home.Placement, id string) string {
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
	src, err := s.groupSources(ctx, id)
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
	src.Packs = active
	g, err := home.FamilyGroup(ctx, src, id, stored.Result)
	if errors.Is(err, business.ErrNoReadyVersion) {
		return row, false, nil
	}
	if err != nil {
		return remineRow{}, false, err
	}
	row.Tables, row.EstimateUsd = len(g.Tables), business.MineUSD(g)
	return row, true, nil
}
