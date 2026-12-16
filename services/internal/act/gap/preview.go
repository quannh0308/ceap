package gap

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const dayLayout = "2006-01-02"

var (
	ErrRunInProgress = errors.New("a run of this program version, mode and day is already active")
	ErrBadRunDay     = errors.New("the run day is not a date")
)

type InProgressError struct {
	RunID string
}

func (e *InProgressError) Error() string { return fmt.Sprintf("run %s: %s", e.RunID, ErrRunInProgress) }

func (e *InProgressError) Unwrap() error { return ErrRunInProgress }

type RunInput struct {
	RunID          string              `json:"runId"`
	ProgramID      string              `json:"programId"`
	ProgramVersion int                 `json:"programVersion"`
	DatasetVersion int                 `json:"datasetVersion"`
	DatasetRows    int                 `json:"datasetRows"`
	RunDay         string              `json:"runDay"`
	Mode           string              `json:"mode"`
	Joins          []store.DatasetRead `json:"joins"`
	Unit           string              `json:"unit"`
}

type Starter interface {
	StartRun(ctx context.Context, in RunInput) error
}

type DatasetVersions interface {
	ListDatasetVersions(ctx context.Context, id string) ([]dataset.Dataset, error)
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Deps struct {
	Programs  program.Store
	Datasets  DatasetVersions
	Runs      store.RunStore
	Starter   Starter
	Events    Publisher
	Executors ExecutorConfigs
	NewID     func() string
	Now       func() time.Time
}

type PreviewRequest struct {
	ProgramID string
	Version   int
	RunDay    string
}

func StartPreview(ctx context.Context, deps Deps, req PreviewRequest) (store.Run, error) {
	r, err := buildRun(ctx, deps, req, store.ModeDryRun)
	if err != nil {
		return store.Run{}, err
	}
	if err := claimRun(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	if err := startWorkflow(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	return r, nil
}

func buildRun(ctx context.Context, deps Deps, req PreviewRequest, mode string) (store.Run, error) {
	v, err := readProgram(ctx, deps.Programs, req)
	if err != nil {
		return store.Run{}, err
	}
	day, err := pickRunDay(req.RunDay, deps.Now())
	if err != nil {
		return store.Run{}, err
	}
	ds, err := pickDatasetVersion(ctx, deps.Datasets, v.DatasetID, day)
	if err != nil {
		return store.Run{}, err
	}
	reads, err := pickReads(ctx, deps.Datasets, v, ds.Version, day)
	if err != nil {
		return store.Run{}, err
	}
	return store.Run{
		RunID: deps.NewID(), ProgramID: v.ID, Mode: mode, Status: store.StatusRunning, RunDay: day,
		ProgramVersion: v.Version, DatasetVersion: ds.Version, DatasetRows: int(ds.RowCount),
		StartedAt: deps.Now().UTC().Truncate(time.Second), Reads: reads,
	}, nil
}

func pickReads(ctx context.Context, versions DatasetVersions, v program.Version, version int, day string) ([]store.DatasetRead, error) {
	reads := []store.DatasetRead{{Name: program.DatasetPlaceholder, DatasetID: v.DatasetID, Version: version}}
	joins := program.ReadJoins(v.SpecYAML)
	for _, name := range program.JoinNames(joins) {
		id := joins[name]
		d, err := pickDatasetVersion(ctx, versions, id, day)
		if err != nil {
			return nil, fmt.Errorf("join %s: %w", name, err)
		}
		reads = append(reads, store.DatasetRead{Name: name, DatasetID: id, Version: d.Version})
	}
	return reads, nil
}

func joinReads(reads []store.DatasetRead) []store.DatasetRead {
	joins := []store.DatasetRead{}
	for _, r := range reads {
		if r.Name != program.DatasetPlaceholder {
			joins = append(joins, r)
		}
	}
	return joins
}

func claimRun(ctx context.Context, deps Deps, r store.Run) error {
	err := deps.Runs.ClaimRun(ctx, r)
	var active *store.ActiveRunError
	if errors.As(err, &active) {
		return &InProgressError{RunID: active.RunID}
	}
	return err
}

func readProgram(ctx context.Context, programs program.Store, req PreviewRequest) (program.Version, error) {
	if req.Version < 0 {
		return program.Version{}, &dataset.FieldError{Field: "version", Reason: "must be 1 or more"}
	}
	if req.Version == 0 {
		return programs.GetLatestProgram(ctx, req.ProgramID)
	}
	return programs.GetProgramVersion(ctx, req.ProgramID, req.Version)
}

func pickRunDay(raw string, now time.Time) (string, error) {
	if raw == "" {
		return now.UTC().Format(dayLayout), nil
	}
	if _, err := time.Parse(dayLayout, raw); err != nil {
		return "", &dataset.FieldError{Field: "runDay", Reason: ErrBadRunDay.Error()}
	}
	return raw, nil
}

func pickDatasetVersion(ctx context.Context, versions DatasetVersions, id, day string) (dataset.Dataset, error) {
	all, err := versions.ListDatasetVersions(ctx, id)
	if err != nil {
		return dataset.Dataset{}, err
	}
	for i := range all {
		d := &all[i]
		ingested := d.CreatedAt.UTC().Format(dayLayout)
		if d.Status == dataset.StatusReady && d.Schema.Status == dataset.SchemaConfirmed && ingested <= day {
			return *d, nil
		}
	}
	return dataset.Dataset{}, fmt.Errorf("dataset %s on or before %s: %w", id, day, program.ErrSchemaNotConfirmed)
}

func startWorkflow(ctx context.Context, deps Deps, r store.Run) error {
	in := RunInput{RunID: r.RunID, ProgramID: r.ProgramID, ProgramVersion: r.ProgramVersion, DatasetVersion: r.DatasetVersion, DatasetRows: r.DatasetRows, RunDay: r.RunDay, Mode: r.Mode, Joins: joinReads(r.Reads)}
	err := deps.Events.Publish(ctx, "RunStarted", in)
	if err == nil {
		err = deps.Starter.StartRun(ctx, in)
	}
	if err == nil {
		return nil
	}
	cause := fmt.Errorf("start run %s: %w", r.RunID, err)
	if markErr := deps.Runs.UpdateRunStatus(ctx, r.RunID, "failed", nil, "start_failed", cause.Error()); markErr != nil {
		return errors.Join(cause, markErr)
	}
	return cause
}
