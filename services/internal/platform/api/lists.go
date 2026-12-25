package api

import (
	"context"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"maps"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type Catalog interface {
	ListDatasets(ctx context.Context, reach access.Reach) ([]dataset.Dataset, error)
	ListPrograms(ctx context.Context, reach access.Reach) ([]program.Version, error)
	ListProgramRuns(ctx context.Context, programID string, limit int) ([]store.Run, error)
}

func (s *Server) ListDatasets(ctx context.Context, req gen.ListDatasetsRequestObject) (gen.ListDatasetsResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, fmt.Errorf("list datasets: %w", err)
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, fmt.Errorf("list datasets: %w", err)
	}
	notes := s.listNotes(ctx, datasets, places)
	s.recordListHits(ctx, dataListHits(datasets, places, notes), places)
	sizes := s.listSizes(ctx, datasets, places)
	items := make([]gen.DatasetSummary, 0, len(datasets))
	for i := range datasets {
		d := &datasets[i]
		confirmed := !d.Schema.ConfirmedAt.IsZero()
		item := gen.DatasetSummary{Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), RowCount: d.RowCount, UpdatedAt: d.UpdatedAt.UTC(), Confirmed: &confirmed, Note: optional(notes[i])}
		if p, ok := places[d.ID]; ok {
			item.Family = &gen.FamilyRef{Id: p.Main, Name: p.Name}
		}
		s.describeSize(ctx, &item, d, sizes)
		items = append(items, item)
	}
	return gen.ListDatasets200JSONResponse{Items: items}, nil
}

func (s *Server) placeTables(ctx context.Context, reach access.Reach, datasets []dataset.Dataset) (map[string]home.Placement, error) {
	programs, err := s.deps.Catalog.ListPrograms(ctx, reach)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for i := range datasets {
		known[datasets[i].ID] = true
	}
	linked, explicit, roles := map[string][]string{}, map[string]int{}, map[string]home.TableRole{}
	labelled := map[string]bool{}
	found := inOrder(len(datasets), func(i int) linkedRead {
		ids, named, labels, err := s.findLinked(ctx, datasets[i].ID, programs)
		return linkedRead{ids, named, labels, err}
	})
	for i := range datasets {
		d := &datasets[i]
		ids, named, labels, err := found[i].ids, found[i].named, found[i].labels, found[i].err
		if err != nil {
			return nil, err
		}
		linked[d.ID] = slices.DeleteFunc(ids, func(o string) bool { return o == d.ID || !known[o] })
		explicit[d.ID] = named
		for i := range labels {
			labelled[labels[i].Dataset] = true
		}
		roles[d.ID] = home.TableRole{Time: d.Schema.TimeColumn != "", Columns: slices.Sorted(maps.Keys(d.Schema.Meanings))}
	}
	for id, r := range roles {
		r.Label = labelled[id]
		roles[id] = r
	}
	return home.PlaceTables(linked, explicit, roles), nil
}

// linkedRead is one dataset's links, read side by side with the others'.
type linkedRead struct {
	ids    []string
	named  int
	labels []business.Label
	err    error
}

func (s *Server) findLinked(ctx context.Context, id string, programs []program.Version) (ids []string, named int, labels []business.Label, err error) {
	ids = business.GroupJoins(id, programs)
	confirmed, err := s.readConfirmed(ctx, id)
	if err != nil {
		return nil, 0, nil, err
	}
	named = len(ids) + len(confirmed)
	if slices.ContainsFunc(programs, func(p program.Version) bool { return p.DatasetID == id }) {
		named++
	}
	stored, _, err := s.readStored(ctx, id)
	if err != nil {
		return nil, 0, nil, err
	}
	for _, r := range stored.Result.Reads {
		confirmed = append(confirmed, r.Dataset)
	}
	for _, c := range confirmed {
		if !slices.Contains(ids, c) {
			ids = append(ids, c)
		}
	}
	return ids, named, stored.Result.Labels, nil
}

func (s *Server) ListPrograms(ctx context.Context, req gen.ListProgramsRequestObject) (gen.ListProgramsResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	programs, err := s.deps.Catalog.ListPrograms(ctx, reach)
	if err != nil {
		return nil, fmt.Errorf("list programs: %w", err)
	}
	items := make([]gen.ProgramSummary, 0, len(programs))
	for i := range programs {
		p := &programs[i]
		runs, err := s.deps.Catalog.ListProgramRuns(ctx, p.ID, 1)
		if err != nil {
			return nil, fmt.Errorf("list programs: %w", err)
		}
		item := gen.ProgramSummary{Id: p.ID, Version: p.Version, Dataset: p.DatasetID, Joins: program.ReadJoins(p.SpecYAML)}
		if len(runs) > 0 {
			item.LastRunStatus = &runs[0].Status
		}
		items = append(items, item)
	}
	return gen.ListPrograms200JSONResponse{Items: items}, nil
}

func (s *Server) ListProgramRuns(ctx context.Context, req gen.ListProgramRunsRequestObject) (gen.ListProgramRunsResponseObject, error) {
	limit := store.ListPageSize
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	if limit < 1 || limit > store.ListPageSize {
		return nil, &dataset.FieldError{Field: "limit", Reason: fmt.Sprintf("must be from 1 to %d", store.ListPageSize)}
	}
	runs, err := s.deps.Catalog.ListProgramRuns(ctx, req.Id, limit)
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", req.Id, err)
	}
	replays := s.replaysAnswers(ctx, req.Id)
	items := make([]gen.RunSummary, 0, len(runs))
	for i := range runs {
		r := &runs[i]
		sum := summariseRun(r)
		if replays && sum.Mode == store.ModeLive {
			sum.Mode = ModeReplay
		}
		items = append(items, sum)
	}
	return gen.ListProgramRuns200JSONResponse{Items: items}, nil
}

// ModeReplay is a live run whose asks replay the answers the data already holds.
const ModeReplay = "replay"

// replaysAnswers is whether the program's asks replay the answers the data already holds, as on data with no
// contact column: its live runs reach nobody, so they read as practice.
func (s *Server) replaysAnswers(ctx context.Context, programID string) bool {
	if s.deps.Ask.Configs == nil {
		return false
	}
	cfg, err := s.deps.Ask.Configs.GetExecutorConfig(ctx, programID, ask.Kind)
	if err != nil {
		return false
	}
	return cfg.Replay.Enabled
}

// summariseRun adds the run's gate cost and its duration, from the approval (or the start of a dry run) to the end.
func summariseRun(r *store.Run) gen.RunSummary {
	out := gen.RunSummary{RunId: r.RunID, Mode: r.Mode, Status: r.Status, StartedAt: r.StartedAt}
	if r.HasCost {
		out.CostUsd = &r.CostUSD
	}
	if !r.FinishedAt.IsZero() {
		from := r.StartedAt
		if !r.ApprovedAt.IsZero() {
			from = r.ApprovedAt
		}
		d := int64(r.FinishedAt.Sub(from).Seconds())
		out.DurationSeconds = &d
	}
	return out
}
