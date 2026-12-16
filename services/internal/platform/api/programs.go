package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func (s *Server) buildDatasetReader() program.DatasetReader {
	return program.DatasetReader{Repo: s.deps.Datasets, Profiles: s.deps.Profiles, Sampler: s.deps.Sampler}
}

func (s *Server) PostPrograms(ctx context.Context, req gen.PostProgramsRequestObject) (gen.PostProgramsResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	if err := checkProgramReads(ctx, access.ReachOf(ctx), req.Body.SpecYaml, req.Body.GapsSql); err != nil {
		return nil, err
	}
	apps, pending := s.buildInstalledApps(ctx)
	sub := program.Submission{SpecYAML: req.Body.SpecYaml, GapsSQL: req.Body.GapsSql, Actor: s.deps.Actor(ctx), Stage: s.cfg.Stage, Now: s.deps.Now(), Apps: apps}
	created, err := program.CreateProgram(ctx, s.deps.Programs, s.buildDatasetReader(), sub)
	if err != nil {
		return nil, err
	}
	if err := s.enableOnCreate(ctx, created, pending); err != nil {
		return nil, err
	}
	if err := s.syncSchedule(ctx, created.Version); err != nil {
		return nil, err
	}
	body := gen.ProgramCreated{
		Id: created.Version.ID, Version: created.Version.Version, Hash: created.Version.Hash,
		Warnings: convertWarnings(created.Warnings),
	}
	if created.New {
		return gen.PostPrograms201JSONResponse(body), nil
	}
	return gen.PostPrograms200JSONResponse(body), nil
}

func (s *Server) GetProgram(ctx context.Context, req gen.GetProgramRequestObject) (gen.GetProgramResponseObject, error) {
	var v program.Version
	var err error
	switch {
	case req.Params.Version == nil:
		v, err = s.deps.Programs.GetLatestProgram(ctx, req.Id)
	case *req.Params.Version < 1:
		return nil, &dataset.FieldError{Field: "version", Reason: "must be 1 or more"}
	default:
		v, err = s.deps.Programs.GetProgramVersion(ctx, req.Id, *req.Params.Version)
	}
	if err != nil {
		return nil, err
	}
	return gen.GetProgram200JSONResponse{
		Id: v.ID, Version: v.Version, Hash: v.Hash, SpecYaml: v.SpecYAML, GapsSql: v.GapsSQL,
		DatasetId: v.DatasetID, Joins: program.ReadJoins(v.SpecYAML), CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt.UTC(),
	}, nil
}

func (s *Server) PostProgramDraft(ctx context.Context, req gen.PostProgramDraftRequestObject) (gen.PostProgramDraftResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	in := program.DraftRequest{DatasetID: req.Body.DatasetId}
	if req.Body.Template != nil {
		in.Template = *req.Body.Template
		if err := s.checkTemplateInstalled(ctx, in.Template); err != nil {
			return nil, err
		}
	}
	if req.Body.Goal != nil {
		in.Goal = *req.Body.Goal
	}
	draft, err := program.DraftProgram(ctx, in, s.buildDatasetReader(), s.deps.Drafter, s.deps.Templates)
	if err != nil {
		return nil, err
	}
	return gen.PostProgramDraft200JSONResponse{
		SpecYaml: draft.SpecYAML, GapsSql: draft.GapsSQL,
		Problems: convertProblems(draft.Problems), Warnings: convertWarnings(draft.Warnings),
	}, nil
}

func convertProblems(problems []program.Problem) []gen.ProgramIssue {
	out := make([]gen.ProgramIssue, len(problems))
	for i, p := range problems {
		out[i] = gen.ProgramIssue{Path: p.Path, Message: p.Message}
	}
	return out
}

func convertWarnings(warnings []program.Warning) []gen.ProgramIssue {
	out := make([]gen.ProgramIssue, len(warnings))
	for i, w := range warnings {
		out[i] = gen.ProgramIssue{Path: w.Path, Message: w.Message}
	}
	return out
}

func (s *Server) enableOnCreate(ctx context.Context, created program.Created, pending *[]string) error {
	if pending == nil || !created.New || created.Version.Version != 1 {
		return nil
	}
	person := s.deps.Person(ctx)
	for _, appID := range slices.Compact(slices.Sorted(slices.Values(*pending))) {
		e := store.AppEnable{ProgramID: created.Version.ID, AppID: appID, EnabledBy: person, EnabledAt: s.deps.Now().UTC()}
		if err := s.deps.AppEnables.PutAppEnable(ctx, e); err != nil {
			return fmt.Errorf("enable %s for new program %s: %w", appID, e.ProgramID, err)
		}
		if err := s.writeAudit(ctx, person, "enable", describeEnableTarget(e.ProgramID, appID)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) syncSchedule(ctx context.Context, v program.Version) error {
	if s.deps.Schedules == nil {
		return nil
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return fmt.Errorf("schedule program %s: the stored spec does not parse", v.ID)
	}
	if err := s.deps.Schedules.SyncSchedule(ctx, b.Spec); err != nil {
		return fmt.Errorf("schedule program %s: %w", v.ID, err)
	}
	return nil
}

func (s *Server) StartScheduledRun(ctx context.Context, programID string) error {
	if err := s.checkRunReads(ctx, programID, 0); err != nil {
		return fmt.Errorf("start the scheduled run of %s: %w", programID, err)
	}
	r, err := gap.StartLiveRun(ctx, s.buildGapDeps(), gap.PreviewRequest{ProgramID: programID})
	if err != nil {
		return fmt.Errorf("start the scheduled run of %s: %w", programID, err)
	}
	slog.InfoContext(ctx, "scheduled run started", "program", programID, "run", r.RunID, "status", r.Status)
	return nil
}
