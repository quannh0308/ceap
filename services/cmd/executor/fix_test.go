package main

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type fakeGlueAPI struct {
	started *glue.StartJobRunInput
	pages   [][]gluetypes.JobRun
	err     error
}

func (f *fakeGlueAPI) StartJobRun(_ context.Context, in *glue.StartJobRunInput, _ ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	f.started = in
	return &glue.StartJobRunOutput{JobRunId: aws.String("jr_9")}, f.err
}

func (f *fakeGlueAPI) GetJobRun(_ context.Context, in *glue.GetJobRunInput, _ ...func(*glue.Options)) (*glue.GetJobRunOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &glue.GetJobRunOutput{JobRun: &gluetypes.JobRun{Id: in.RunId, Arguments: map[string]string{fix.ActionIDArg: "a1"}}}, nil
}

func (f *fakeGlueAPI) GetJobRuns(_ context.Context, in *glue.GetJobRunsInput, _ ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	n := 0
	if in.NextToken != nil {
		n = 1
	}
	out := &glue.GetJobRunsOutput{JobRuns: f.pages[n]}
	if n+1 < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func TestGlueJobsStartsAndFindsRuns(t *testing.T) {
	api := &fakeGlueAPI{pages: [][]gluetypes.JobRun{
		{{Id: aws.String("jr_1"), Arguments: map[string]string{fix.ActionIDArg: "other"}}},
		{{Id: aws.String("jr_2"), Arguments: map[string]string{fix.ActionIDArg: "a1"}}},
	}}
	jobs := glueJobs{client: api}
	id, err := jobs.StartJobRun(context.Background(), "ceap-dev-taxi-load", map[string]string{"--x": "y"})
	if err != nil || id != "jr_9" || aws.ToString(api.started.JobName) != "ceap-dev-taxi-load" {
		t.Fatalf("id %q, err %v", id, err)
	}
	found, ok, err := jobs.FindRunByAction(context.Background(), "ceap-dev-taxi-load", "a1")
	if err != nil || !ok || found != "jr_2" {
		t.Fatalf("found %q %v %v", found, ok, err)
	}
	if _, ok, err := jobs.FindRunByAction(context.Background(), "ceap-dev-taxi-load", "none"); ok || err != nil {
		t.Fatalf("ok %v, err %v", ok, err)
	}
}

func TestGlueJobsWrapsErrors(t *testing.T) {
	boom := errors.New("boom")
	jobs := glueJobs{client: &fakeGlueAPI{err: boom}}
	if _, err := jobs.StartJobRun(context.Background(), "j", nil); !errors.Is(err, boom) {
		t.Fatalf("start err = %v", err)
	}
	if _, _, err := jobs.FindRunByAction(context.Background(), "j", "a"); !errors.Is(err, boom) {
		t.Fatalf("find err = %v", err)
	}
	if _, err := jobs.ReadRunArguments(context.Background(), "j", "jr"); !errors.Is(err, boom) {
		t.Fatalf("read err = %v", err)
	}
}

func TestExecuteFixesReadsTheProgramFixAction(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	deps.programs = fakePrograms{spec: string(spec)}
	actions := &noActions{}
	deps.fix = fix.Deps{Actions: actions}
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: fix.Kind})
	if err != nil || got.(fix.Summary).Kind != fix.Kind || actions.listed != 1 {
		t.Fatalf("got %+v, listed %d, err %v", got, actions.listed, err)
	}
	deps.programs = fakePrograms{spec: catalogSpec(t)}
	got, err = executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: fix.Kind})
	if err != nil || got.(fix.Summary).Kind != fix.Kind || actions.listed != 1 {
		t.Fatalf("a program without a fix action must skip the fix kind: got %+v, listed %d, err %v", got, actions.listed, err)
	}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: fix.Kind}); err == nil {
		t.Fatal("a dry run must not fix")
	}
}

func TestGlueJobsReadsRunArguments(t *testing.T) {
	args, err := glueJobs{client: &fakeGlueAPI{}}.ReadRunArguments(context.Background(), "j", "jr_1")
	if err != nil || args[fix.ActionIDArg] != "a1" {
		t.Fatalf("args %v, err %v", args, err)
	}
}

func TestExecuteFixesRoutesAJobStateEvent(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	deps.jobs.Jobs = glueJobs{client: &fakeGlueAPI{err: errors.New("boom")}}
	_, err := executeKind(context.Background(), deps, executeInput{Kind: fix.Kind, Event: eventJobState, JobName: "j", JobRunID: "jr", State: "FAILED"})
	if err == nil {
		t.Fatal("the job state event must reach result capture")
	}
}
