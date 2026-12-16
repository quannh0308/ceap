package gap

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var (
	now     = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	errBoom = errors.New("boom")
)

type fakePrograms struct{ latest int }

func (f *fakePrograms) PutProgramVersion(context.Context, program.Version) error { return nil }

func (f *fakePrograms) GetLatestProgram(ctx context.Context, id string) (program.Version, error) {
	return f.GetProgramVersion(ctx, id, f.latest)
}

func (f *fakePrograms) GetProgramVersion(_ context.Context, id string, version int) (program.Version, error) {
	if id != "catalog-fill" || version > f.latest {
		return program.Version{}, program.ErrProgramNotFound
	}
	return program.Version{ID: id, Version: version, DatasetID: "online_retail"}, nil
}

type fakeVersions struct {
	all []dataset.Dataset
	err error
}

func (f fakeVersions) ListDatasetVersions(context.Context, string) ([]dataset.Dataset, error) {
	return f.all, f.err
}

type fakeRuns struct {
	running  *store.Run
	findErr  error
	putErr   error
	put      []store.Run
	statuses []string
}

func (f *fakeRuns) ClaimRun(_ context.Context, r store.Run) error {
	if f.running != nil {
		return &store.ActiveRunError{RunID: f.running.RunID}
	}
	if f.findErr != nil {
		return f.findErr
	}
	f.put = append(f.put, r)
	return f.putErr
}

func (f *fakeRuns) GetRun(context.Context, string) (store.Run, error) { return store.Run{}, nil }

func (f *fakeRuns) FindApproval(context.Context, string, int) (store.Run, bool, error) {
	return store.Run{}, false, nil
}

func (f *fakeRuns) ApproveRun(context.Context, string, string, string, time.Time) (store.Run, error) {
	return store.Run{}, nil
}

func (f *fakeRuns) RejectRun(context.Context, string, string, string, time.Time) (store.Run, error) {
	return store.Run{}, nil
}

func (f *fakeRuns) UpdateRunStatus(_ context.Context, _, status string, _ *chooser.Preview, code, _ string) error {
	f.statuses = append(f.statuses, status+"/"+code)
	return nil
}

type fakeStarter struct {
	in  []RunInput
	err error
}

func (f *fakeStarter) StartRun(_ context.Context, in RunInput) error {
	f.in = append(f.in, in)
	return f.err
}

type fakeEvents struct {
	sent []string
	err  error
}

func (f *fakeEvents) Publish(_ context.Context, detailType string, _ any) error {
	f.sent = append(f.sent, detailType)
	return f.err
}

func buildVersion(version int, day string, schema dataset.SchemaStatus) dataset.Dataset {
	created, _ := time.Parse(dayLayout, day)
	return dataset.Dataset{ID: "online_retail", Version: version, Status: dataset.StatusReady, RowCount: int64(1000 * version), CreatedAt: created, Schema: dataset.Schema{Status: schema}}
}

func buildDeps() (Deps, *fakeRuns, *fakeStarter, *fakeEvents) {
	runs, starter, events := &fakeRuns{}, &fakeStarter{}, &fakeEvents{}
	versions := fakeVersions{all: []dataset.Dataset{
		buildVersion(3, "2026-12-10", dataset.SchemaConfirmed),
		buildVersion(2, "2026-12-01", dataset.SchemaProposed),
		buildVersion(1, "2026-11-01", dataset.SchemaConfirmed),
	}}
	deps := Deps{
		Programs: &fakePrograms{latest: 3}, Datasets: versions, Runs: runs, Starter: starter, Events: events,
		NewID: func() string { return "01JF3Q8M6Y4K2T9W0B5N7C1D2E" }, Now: func() time.Time { return now },
	}
	return deps, runs, starter, events
}

func TestStartPreviewUsesTheLatestVersionAndToday(t *testing.T) {
	deps, runs, starter, events := buildDeps()
	got, err := StartPreview(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
	if err != nil {
		t.Fatal(err)
	}
	want := store.Run{
		RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2E", ProgramID: "catalog-fill", Mode: "dry_run", Status: "running", RunDay: "2026-12-09",
		ProgramVersion: 3, DatasetVersion: 1, DatasetRows: 1000, StartedAt: now,
		Reads: []store.DatasetRead{{Name: "dataset", DatasetID: "online_retail", Version: 1}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("run (-want +got):\n%s", diff)
	}
	if len(runs.put) != 1 || len(starter.in) != 1 || starter.in[0].DatasetVersion != 1 || starter.in[0].Mode != "dry_run" {
		t.Fatalf("put %v, started %v", runs.put, starter.in)
	}
	if diff := cmp.Diff([]string{"RunStarted"}, events.sent); diff != "" {
		t.Fatalf("events (-want +got):\n%s", diff)
	}
}

func TestStartPreviewPicksTheConfirmedVersionOfTheRunDay(t *testing.T) {
	deps, _, _, _ := buildDeps()
	got, err := StartPreview(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill", Version: 2, RunDay: "2026-12-10"})
	if err != nil {
		t.Fatal(err)
	}
	if got.DatasetVersion != 3 || got.ProgramVersion != 2 || got.RunDay != "2026-12-10" {
		t.Fatalf("run %+v", got)
	}
}

func TestStartPreviewErrors(t *testing.T) {
	cases := []struct {
		name string
		req  PreviewRequest
		edit func(*Deps, *fakeRuns, *fakeStarter, *fakeEvents)
		want error
	}{
		{"unknown program", PreviewRequest{ProgramID: "nope"}, nil, program.ErrProgramNotFound},
		{"unknown version", PreviewRequest{ProgramID: "catalog-fill", Version: 9}, nil, program.ErrProgramNotFound},
		{"negative version", PreviewRequest{ProgramID: "catalog-fill", Version: -1}, nil, dataset.ErrInvalid},
		{"bad day", PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-13-01"}, nil, dataset.ErrInvalid},
		{"no confirmed version yet", PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-10-01"}, nil, program.ErrSchemaNotConfirmed},
		{"versions fail", PreviewRequest{ProgramID: "catalog-fill"}, func(d *Deps, _ *fakeRuns, _ *fakeStarter, _ *fakeEvents) { d.Datasets = fakeVersions{err: errBoom} }, errBoom},
		{"already running", PreviewRequest{ProgramID: "catalog-fill"}, func(_ *Deps, r *fakeRuns, _ *fakeStarter, _ *fakeEvents) { r.running = &store.Run{RunID: "R1"} }, ErrRunInProgress},
		{"find fails", PreviewRequest{ProgramID: "catalog-fill"}, func(_ *Deps, r *fakeRuns, _ *fakeStarter, _ *fakeEvents) { r.findErr = errBoom }, errBoom},
		{"put fails", PreviewRequest{ProgramID: "catalog-fill"}, func(_ *Deps, r *fakeRuns, _ *fakeStarter, _ *fakeEvents) { r.putErr = errBoom }, errBoom},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps, runs, starter, events := buildDeps()
			if tc.edit != nil {
				tc.edit(&deps, runs, starter, events)
			}
			if _, err := StartPreview(context.Background(), deps, tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestStartPreviewNamesTheRunningRun(t *testing.T) {
	deps, runs, _, _ := buildDeps()
	runs.running = &store.Run{RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2X"}
	_, err := StartPreview(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
	var busy *InProgressError
	if !errors.As(err, &busy) || busy.RunID != "01JF3Q8M6Y4K2T9W0B5N7C1D2X" {
		t.Fatalf("err = %v", err)
	}
}

func TestStartPreviewMarksTheRunFailedWhenItCannotStart(t *testing.T) {
	for _, name := range []string{"event", "start"} {
		t.Run(name, func(t *testing.T) {
			deps, runs, starter, events := buildDeps()
			if name == "event" {
				events.err = errBoom
			} else {
				starter.err = errBoom
			}
			if _, err := StartPreview(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"}); !errors.Is(err, errBoom) {
				t.Fatalf("err = %v", err)
			}
			if diff := cmp.Diff([]string{"failed/start_failed"}, runs.statuses); diff != "" {
				t.Fatalf("statuses (-want +got):\n%s", diff)
			}
		})
	}
}

type fakeSFN struct {
	in  *sfn.StartExecutionInput
	err error
}

func (f *fakeSFN) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.in = in
	return &sfn.StartExecutionOutput{}, f.err
}

func TestStepFunctionsStarterNamesTheExecutionAfterTheRun(t *testing.T) {
	fake := &fakeSFN{}
	in := RunInput{RunID: "R1", ProgramID: "catalog-fill", ProgramVersion: 3, DatasetVersion: 1, RunDay: "2026-12-09", Mode: "dry_run"}
	if err := NewStepFunctionsStarter(fake, "arn:run").StartRun(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	var got RunInput
	if err := json.Unmarshal([]byte(aws.ToString(fake.in.Input)), &got); err != nil {
		t.Fatal(err)
	}
	if !cmp.Equal(got, in) || aws.ToString(fake.in.Name) != "R1" || aws.ToString(fake.in.StateMachineArn) != "arn:run" {
		t.Fatalf("input %+v", fake.in)
	}
	fake.err = errBoom
	if err := NewStepFunctionsStarter(fake, "arn:run").StartRun(context.Background(), in); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestNewRunIDIsAULID(t *testing.T) {
	a, b := NewRunID(), NewRunID()
	if !regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`).MatchString(a) || a == b {
		t.Fatalf("ids %s %s", a, b)
	}
}

func TestStepFunctionsStarterContinuesTheLambdaTrace(t *testing.T) {
	t.Setenv("_X_AMZN_TRACE_ID", "Root=1-a-b;Parent=c;Sampled=1")
	fake := &fakeSFN{}
	if err := NewStepFunctionsStarter(fake, "arn:run").StartRun(context.Background(), RunInput{RunID: "R2"}); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.TraceHeader) != "Root=1-a-b;Parent=c;Sampled=1" {
		t.Fatalf("trace header %v", fake.in.TraceHeader)
	}
}
