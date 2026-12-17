package logrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

// LogVersion is the one version of an append dataset; each run adds its rows to it under _run.
const LogVersion = 1

var (
	ErrNotLogs     = errors.New("the source is not a logs source")
	ErrNotAppend   = errors.New("the dataset already holds versions that are not a log dataset")
	ErrSourceCheck = errors.New("the source has not passed its access check")
)

// RunInput is the log run state machine's input.
type RunInput struct {
	Dataset   string        `json:"dataset"`
	Run       int           `json:"run"`
	Source    source.Source `json:"source"`
	Rerun     bool          `json:"rerun,omitempty"`
	TimeField string        `json:"timeField"`
}

// Machine starts the log run state machine.
type Machine interface {
	StartLogRun(ctx context.Context, in RunInput) error
}

// Starter begins log runs for the connector's handoff.
type Starter struct {
	Datasets dataset.Repository
	Sources  interface {
		GetSource(ctx context.Context, id string) (source.Source, error)
	}
	Store interface {
		TakeRun(ctx context.Context, dataset string) (int, error)
	}
	Machine Machine
}

// Start registers version 1 of an append dataset on its first run, takes the next run number and starts the run.
func (st Starter) Start(ctx context.Context, datasetID, sourceID, timeField string, now time.Time) (int, error) {
	s, err := st.Sources.GetSource(ctx, sourceID)
	if err != nil {
		return 0, err
	}
	if s.Target != source.TargetLogs {
		return 0, fmt.Errorf("%w: %s has target %s", ErrNotLogs, sourceID, s.Target)
	}
	if err := st.ensureVersion(ctx, datasetID, s, now); err != nil {
		return 0, err
	}
	run, err := st.Store.TakeRun(ctx, datasetID)
	if err != nil {
		return 0, err
	}
	return run, st.Machine.StartLogRun(ctx, RunInput{Dataset: datasetID, Run: run, Source: s, TimeField: timeField})
}

func (st Starter) ensureVersion(ctx context.Context, id string, s source.Source, now time.Time) error {
	latest, err := st.Datasets.GetLatestDataset(ctx, id)
	if errors.Is(err, dataset.ErrNotFound) {
		from := s.URL
		if s.Kind == source.KindS3 {
			from = "s3://" + s.Bucket + "/" + s.Prefix
		}
		d := dataset.Dataset{ID: id, Version: LogVersion, Kind: dataset.KindAppend, Format: dataset.FormatParquet, FileName: from,
			Status: dataset.StatusPendingUpload, Table: dataset.TableName(id), CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
		return st.Datasets.PutDatasetVersion(ctx, d)
	}
	if err != nil {
		return err
	}
	if latest.Version != LogVersion || latest.Kind != dataset.KindAppend {
		return fmt.Errorf("%w: %s", ErrNotAppend, id)
	}
	return nil
}

type executionStarter interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

// StepFunctions starts ceap-<stage>-logrun.
type StepFunctions struct {
	Client executionStarter
	Arn    string
}

func (m StepFunctions) StartLogRun(ctx context.Context, in RunInput) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode log run %d of %s: %w", in.Run, in.Dataset, err)
	}
	name := fmt.Sprintf("%s-r%d-%d", in.Dataset, in.Run, time.Now().Unix())
	if _, err := m.Client.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(m.Arn), Name: aws.String(name), Input: aws.String(string(body))}); err != nil {
		return fmt.Errorf("start log run %d of %s: %w", in.Run, in.Dataset, err)
	}
	return nil
}

// Runner is the connector's handoff to the log run: it handles the connectors whose kind is logs.
type Runner struct {
	Starter
	Kinds func(appID, name string) string
}

func (r Runner) Handles(appID, name string) bool {
	return r.Kinds != nil && r.Kinds(appID, name) == "logs"
}
