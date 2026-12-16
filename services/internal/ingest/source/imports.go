package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var (
	ErrNotBuilt      = errors.New("this import kind is not built yet")
	ErrStaleEstimate = errors.New("the estimate is not the one this import holds")
	ErrNoPerson      = errors.New("the request has no token subject")
)

// Import is one copy of a source into one dataset version.
type Import struct {
	Dataset    string
	Version    int
	Source     string
	Estimate   *Estimate
	StartedBy  string
	FailedKeys []string
	CreatedAt  time.Time
}

// Store keeps sources and imports.
type Store interface {
	PutSource(ctx context.Context, s Source) error
	GetSource(ctx context.Context, id string) (Source, error)
	PutCheck(ctx context.Context, id string, c Check) error
	PutImport(ctx context.Context, im Import) error
	GetImport(ctx context.Context, datasetID string, version int) (Import, error)
	MarkImportStarted(ctx context.Context, datasetID string, version int, by, estimateID string) error
}

// Checker runs an access check as the copier role.
type Checker interface {
	CheckAccess(ctx context.Context, s Source) (Check, error)
}

// Workflow starts the import state machine in one of its two modes.
type Workflow interface {
	StartWorkflow(ctx context.Context, in WorkflowInput) error
}

// WorkflowInput is the import state machine's input: list and estimate, or copy and hand off.
type WorkflowInput struct {
	Mode    string `json:"mode"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	Source  Source `json:"source"`
}

// Deps are what the import routes call.
type Deps struct {
	Store    Store
	Datasets dataset.Repository
	Checker  Checker
	Workflow Workflow
	Stage    Stage
}

func RegisterSource(ctx context.Context, store Store, st Stage, s Source, now time.Time) (Source, error) {
	s, err := ValidateSource(s, st)
	if err != nil {
		return Source{}, err
	}
	s.CreatedAt = now.UTC().Truncate(time.Second)
	if err := store.PutSource(ctx, s); err != nil {
		return Source{}, err
	}
	return s, nil
}

func CheckSource(ctx context.Context, d Deps, id string) (Source, error) {
	s, err := d.Store.GetSource(ctx, id)
	if err != nil {
		return Source{}, err
	}
	if s.Kind != KindS3 {
		return Source{}, fmt.Errorf("check source %s: %w", id, ErrNotBuilt)
	}
	c, err := d.Checker.CheckAccess(ctx, s)
	if err != nil {
		return Source{}, err
	}
	if err := d.Store.PutCheck(ctx, id, c); err != nil {
		return Source{}, err
	}
	s.Check = &c
	return s, nil
}

func CreateImport(ctx context.Context, d Deps, datasetID, sourceID string, now time.Time) (Import, dataset.Dataset, error) {
	s, err := d.Store.GetSource(ctx, sourceID)
	if err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	if s.Kind != KindS3 || s.Target != TargetIngest {
		return Import{}, dataset.Dataset{}, &FieldError{Field: "source", Reason: "only s3 sources with the ingest target import in this version"}
	}
	v, err := dataset.RegisterImportVersion(ctx, d.Datasets, datasetID, "s3://"+s.Bucket+"/"+s.Prefix, now)
	if err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	im := Import{Dataset: datasetID, Version: v.Version, Source: s.ID, CreatedAt: now.UTC().Truncate(time.Second)}
	if err := d.Store.PutImport(ctx, im); err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	if err := d.Workflow.StartWorkflow(ctx, WorkflowInput{Mode: "list", ID: datasetID, Version: v.Version, Source: s}); err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	return im, v, nil
}

func ReadImport(ctx context.Context, d Deps, datasetID string, version int) (Import, dataset.Dataset, error) {
	v, err := d.Datasets.GetDatasetVersion(ctx, datasetID, version)
	if err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	im, err := d.Store.GetImport(ctx, datasetID, version)
	return im, v, err
}

func StartCopy(ctx context.Context, d Deps, datasetID string, version int, estimateID, person string) (Import, dataset.Dataset, error) {
	if person == "" {
		return Import{}, dataset.Dataset{}, ErrNoPerson
	}
	im, v, err := ReadImport(ctx, d, datasetID, version)
	if err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	if v.Status != dataset.StatusEstimated {
		return Import{}, dataset.Dataset{}, &dataset.StatusError{ID: datasetID, Version: version, Status: v.Status, Err: dataset.ErrBusy}
	}
	if im.Estimate == nil || im.Estimate.ID != estimateID {
		return Import{}, dataset.Dataset{}, &FieldError{Field: "estimateId", Reason: ErrStaleEstimate.Error()}
	}
	s, err := d.Store.GetSource(ctx, im.Source)
	if err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	if err := d.Store.MarkImportStarted(ctx, datasetID, version, person, estimateID); err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	if err := d.Workflow.StartWorkflow(ctx, WorkflowInput{Mode: "copy", ID: datasetID, Version: version, Source: s}); err != nil {
		return Import{}, dataset.Dataset{}, err
	}
	im.StartedBy, v.Status = person, dataset.StatusCopying
	return im, v, nil
}

type lambdaInvoker interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

// LambdaChecker runs the access check in the copier Lambda, so the check uses the copier's own rights.
type LambdaChecker struct {
	Client   lambdaInvoker
	Function string
}

func (l LambdaChecker) CheckAccess(ctx context.Context, s Source) (Check, error) {
	body, err := json.Marshal(map[string]any{"op": "check", "source": s})
	if err != nil {
		return Check{}, fmt.Errorf("encode the check of %s: %w", s.ID, err)
	}
	out, err := l.Client.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(l.Function), Payload: body})
	if err != nil {
		return Check{}, fmt.Errorf("check source %s: %w", s.ID, err)
	}
	if out.FunctionError != nil {
		return Check{}, fmt.Errorf("check source %s: %s", s.ID, out.Payload)
	}
	var got struct {
		Check Check `json:"check"`
	}
	if err := json.Unmarshal(out.Payload, &got); err != nil {
		return Check{}, fmt.Errorf("decode the check of %s: %w", s.ID, err)
	}
	return got.Check, nil
}

type executionStarter interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

// Machine starts the import state machine.
type Machine struct {
	Client executionStarter
	Arn    string
}

func (m Machine) StartWorkflow(ctx context.Context, in WorkflowInput) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode the %s step of %s: %w", in.Mode, in.ID, err)
	}
	name := fmt.Sprintf("%s-%d-%s-%d", in.ID, in.Version, in.Mode, time.Now().Unix())
	if _, err := m.Client.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(m.Arn), Name: aws.String(name), Input: aws.String(string(body))}); err != nil {
		return fmt.Errorf("start the %s step of %s version %d: %w", in.Mode, in.ID, in.Version, err)
	}
	return nil
}
