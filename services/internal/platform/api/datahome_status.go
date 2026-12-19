package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var ErrHomeStoreMissing = errors.New("this stage keeps no data home state")

func (s *Server) GetDatasetStatusColumns(ctx context.Context, req gen.GetDatasetStatusColumnsRequestObject) (gen.GetDatasetStatusColumnsResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out, err := s.readStatusColumns(ctx, f)
	return gen.GetDatasetStatusColumns200JSONResponse(out), err
}

func (s *Server) SetDatasetStatusColumns(ctx context.Context, req gen.SetDatasetStatusColumnsRequestObject) (gen.SetDatasetStatusColumnsResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.writeStatusSetting(ctx, f, req.Body.Enabled); err != nil {
		return nil, err
	}
	out, err := s.readStatusColumns(ctx, f)
	return gen.SetDatasetStatusColumns200JSONResponse(out), err
}

func (s *Server) turnStatusOn(ctx context.Context, x home.Facts, a home.Action) (home.Action, error) {
	if !x.StatusOn {
		if err := s.writeStatusSetting(ctx, x.Family, true); err != nil {
			return home.Action{}, err
		}
	}
	a.State = home.StateRunning
	return a, nil
}

func (s *Server) writeStatusSetting(ctx context.Context, f home.Family, enabled bool) error {
	if s.deps.Home.Blobs == nil {
		return ErrHomeStoreMissing
	}
	actor := s.deps.Actor(ctx)
	if actor == "" {
		return dataset.ErrNoActor
	}
	setting := home.Setting{Enabled: enabled, By: actor, At: s.deps.Now().UTC().Truncate(time.Second)}
	if err := home.WriteSetting(ctx, s.deps.Home.Blobs, f.ID, setting); err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	return s.startStatusJob(ctx, f)
}

func (s *Server) startStatusJob(ctx context.Context, f home.Family) error {
	if s.deps.Home.Jobs == nil || s.deps.Home.StatusJob == "" {
		return nil
	}
	var programs []string
	for _, id := range []string{home.ActionReviews, home.ActionPhotos, home.ActionQuestions} {
		pid := home.ProgramID(id, f.ID)
		if _, err := s.deps.Programs.GetLatestProgram(ctx, pid); err == nil {
			programs = append(programs, pid)
		}
	}
	plan := home.PlanStatus(f, programs)
	preds, err := s.readPredictions(ctx, f.ID)
	if err != nil {
		return err
	}
	low, ok := preds[home.OutcomeLowScore]
	plan.Risk = home.PlanRisk(low, ok && f.Shop.Orders == f.ID)
	return s.deps.Home.Jobs.StartJob(ctx, s.deps.Home.StatusJob, plan)
}

type statusColumn = struct {
	Description string `json:"description"`
	Name        string `json:"name"`
}

type statusCount = struct {
	NextAction string `json:"nextAction"`
	Rows       int64  `json:"rows"`
}

func (s *Server) readStatusColumns(ctx context.Context, f home.Family) (gen.StatusColumns, error) {
	main := f.Table(f.ID)
	out := gen.StatusColumns{Id: f.ID, Entity: strings.Join(main.Key, ", "), Columns: []statusColumn{}, Counts: []statusCount{}, Sample: []map[string]string{}}
	for _, c := range home.DescribeStatusColumns(f) {
		out.Columns = append(out.Columns, statusColumn{Name: c.Name, Description: c.Description})
	}
	if s.deps.Home.Blobs == nil {
		return out, nil
	}
	setting, err := home.ReadSetting(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return gen.StatusColumns{}, err
	}
	out.Enabled = setting.Enabled
	r, ok, err := home.ReadStatusResult(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil || !ok {
		return out, err
	}
	out.Table, out.Rows, out.LastWritten = optional(r.Table), r.Rows, parseBuiltAt(r.LastWritten)
	for _, c := range r.Counts {
		out.Counts = append(out.Counts, statusCount{NextAction: c.NextAction, Rows: c.Rows})
	}
	if r.Sample != nil {
		out.Sample = r.Sample
	}
	if r.Risk != nil {
		out.Risk = &struct {
			High   int64   `json:"high"`
			Scored int64   `json:"scored"`
			TopCut float64 `json:"topCut"`
		}{r.Risk.High, r.Risk.Scored, r.Risk.TopCut}
	}
	return out, nil
}

// RefreshHome rebuilds the stale rollup and, when turned on, the status columns of a dataset, or of the dataset a program reads.
func (s *Server) RefreshHome(ctx context.Context, datasetID, programID string) error {
	if datasetID == "" {
		v, err := s.deps.Programs.GetLatestProgram(ctx, programID)
		if errors.Is(err, program.ErrProgramNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("refresh the home of program %s: %w", programID, err)
		}
		datasetID = v.DatasetID
	}
	f, _, err := s.loadFamily(ctx, datasetID)
	if errors.Is(err, dataset.ErrNotFound) {
		slog.InfoContext(ctx, "no ready family to refresh", "dataset", datasetID)
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.refreshRollup(ctx, f); err != nil {
		return err
	}
	if err := s.refreshBrain(ctx, f); err != nil {
		return err
	}
	if s.deps.Home.Blobs == nil {
		return nil
	}
	if _, _, err := s.familyStory(ctx, f); err != nil {
		slog.WarnContext(ctx, "telling the story failed", "dataset", f.ID, "error", err)
	}
	if err := s.refreshFindings(ctx, f); err != nil {
		slog.WarnContext(ctx, "reading what the models found failed", "dataset", f.ID, "error", err)
	}
	if err := s.composeBrief(ctx, f.ID); err != nil {
		slog.WarnContext(ctx, "writing CEAP's brief failed", "dataset", f.ID, "error", err)
	}
	setting, err := home.ReadSetting(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil || !setting.Enabled {
		return err
	}
	return s.startStatusJob(ctx, f)
}
