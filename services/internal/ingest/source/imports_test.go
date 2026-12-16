package source

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type memStore struct {
	sources map[string]Source
	imports map[string]Import
	err     error
}

func (m *memStore) PutSource(_ context.Context, s Source) error {
	if _, ok := m.sources[s.ID]; ok {
		return ErrTaken
	}
	m.sources[s.ID] = s
	return m.err
}

func (m *memStore) GetSource(_ context.Context, id string) (Source, error) {
	s, ok := m.sources[id]
	if !ok {
		return Source{}, ErrNotFound
	}
	return s, m.err
}

func (m *memStore) PutCheck(_ context.Context, id string, c Check) error {
	s := m.sources[id]
	s.Check = &c
	m.sources[id] = s
	return m.err
}

func (m *memStore) PutImport(_ context.Context, im Import) error {
	m.imports[im.Dataset] = im
	return m.err
}

func (m *memStore) GetImport(_ context.Context, id string, _ int) (Import, error) {
	im, ok := m.imports[id]
	if !ok {
		return Import{}, ErrNotFound
	}
	return im, nil
}

func (m *memStore) MarkImportStarted(_ context.Context, id string, _ int, by, _ string) error {
	im := m.imports[id]
	im.StartedBy = by
	m.imports[id] = im
	return m.err
}

type memVersions struct {
	latest *dataset.Dataset
	put    []dataset.Dataset
}

func (m *memVersions) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	if m.latest == nil {
		return dataset.Dataset{}, dataset.ErrNotFound
	}
	return *m.latest, nil
}

func (m *memVersions) PutDatasetVersion(_ context.Context, d dataset.Dataset) error {
	m.put = append(m.put, d)
	m.latest = &d
	return nil
}

func (m *memVersions) GetDatasetVersion(ctx context.Context, id string, _ int) (dataset.Dataset, error) {
	return m.GetLatestDataset(ctx, id)
}

func (m *memVersions) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

type fakeChecker struct{ err error }

func (f fakeChecker) CheckAccess(context.Context, Source) (Check, error) {
	return Check{OK: true, SampleKey: "k"}, f.err
}

type fakeWorkflow struct {
	started []WorkflowInput
	err     error
}

func (f *fakeWorkflow) StartWorkflow(_ context.Context, in WorkflowInput) error {
	f.started = append(f.started, in)
	return f.err
}

var t0 = time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)

func newDeps() (Deps, *memStore, *memVersions, *fakeWorkflow) {
	st := &memStore{sources: map[string]Source{"noaa": noaa}, imports: map[string]Import{}}
	st.sources["noaa"] = Source{ID: "noaa", Kind: KindS3, Target: TargetIngest, Bucket: "noaa-ghcn-pds", Prefix: "csv/by_year/", Access: AccessOpen}
	v, wf := &memVersions{}, &fakeWorkflow{}
	return Deps{Store: st, Datasets: v, Checker: fakeChecker{}, Workflow: wf, Stage: stage}, st, v, wf
}

func TestRegisterSourceValidatesAndStamps(t *testing.T) {
	d, st, _, _ := newDeps()
	got, err := RegisterSource(context.Background(), d.Store, stage, Source{ID: "noaa2", Kind: KindS3, Target: TargetIngest, Bucket: "noaa-ghcn-pds", Access: AccessOpen}, t0.Add(time.Millisecond))
	if err != nil || got.Region != "us-east-1" || !got.CreatedAt.Equal(t0) || st.sources["noaa2"].ID != "noaa2" {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := RegisterSource(context.Background(), d.Store, stage, got, t0); !errors.Is(err, ErrTaken) {
		t.Fatalf("taken %v", err)
	}
	if _, err := RegisterSource(context.Background(), d.Store, stage, Source{ID: "x"}, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid %v", err)
	}
}

func TestCheckSourceStoresTheResult(t *testing.T) {
	d, st, _, _ := newDeps()
	got, err := CheckSource(context.Background(), d, "noaa")
	if err != nil || !got.Check.OK || st.sources["noaa"].Check == nil {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := CheckSource(context.Background(), d, "ghost"); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("missing %v", err)
	}
	st.sources["web"] = Source{ID: "web", Kind: KindURL}
	if _, err := CheckSource(context.Background(), d, "web"); !errors.Is(err, ErrNotBuilt) {
		t.Fatalf("url %v", err)
	}
	d.Checker = fakeChecker{err: errors.New("lambda down")}
	if _, err := CheckSource(context.Background(), d, "noaa"); err == nil {
		t.Fatal("want checker error")
	}
	d.Checker, st.err = fakeChecker{}, errors.New("ddb down")
	if _, err := CheckSource(context.Background(), d, "noaa"); err == nil {
		t.Fatal("want store error")
	}
}

func TestCreateImportRegistersAListingVersionAndStartsTheList(t *testing.T) {
	d, st, v, wf := newDeps()
	v.latest = &dataset.Dataset{ID: "weather", Version: 3, Status: dataset.StatusReady}
	im, got, err := CreateImport(context.Background(), d, "weather", "noaa", t0)
	if err != nil || got.Version != 4 || got.Status != dataset.StatusListing || got.FileName != "s3://noaa-ghcn-pds/csv/by_year/" || im.Source != "noaa" {
		t.Fatalf("im %+v v %+v %v", im, got, err)
	}
	if wf.started[0].Mode != "list" || wf.started[0].Version != 4 || st.imports["weather"].Version != 4 {
		t.Fatalf("started %+v", wf.started)
	}
	if _, _, err := CreateImport(context.Background(), d, "weather", "noaa", t0); !errors.Is(err, dataset.ErrBusy) {
		t.Fatalf("busy %v", err)
	}
	st.sources["logs"] = Source{ID: "logs", Kind: KindS3, Target: TargetLogs}
	var field *FieldError
	if _, _, err := CreateImport(context.Background(), d, "other", "logs", t0); !errors.As(err, &field) || field.Field != "source" {
		t.Fatalf("logs %v", err)
	}
	if _, _, err := CreateImport(context.Background(), d, "other", "ghost", t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ghost %v", err)
	}
	if _, _, err := CreateImport(context.Background(), d, "Bad", "noaa", t0); !errors.Is(err, dataset.ErrInvalid) {
		t.Fatalf("bad id %v", err)
	}
}

func TestCreateImportErrors(t *testing.T) {
	d, _, _, wf := newDeps()
	wf.err = errors.New("sfn down")
	if _, _, err := CreateImport(context.Background(), d, "weather", "noaa", t0); err == nil {
		t.Fatal("want workflow error")
	}
	d, st, _, _ := newDeps()
	st.err = errors.New("ddb down")
	if _, _, err := CreateImport(context.Background(), d, "weather", "noaa", t0); err == nil {
		t.Fatal("want store error")
	}
}

func TestStartCopyNeedsTheSeenEstimate(t *testing.T) {
	d, st, v, wf := newDeps()
	v.latest = &dataset.Dataset{ID: "weather", Version: 1, Status: dataset.StatusEstimated}
	st.imports["weather"] = Import{Dataset: "weather", Version: 1, Source: "noaa", Estimate: &Estimate{ID: "e1"}}
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", ""); !errors.Is(err, ErrNoPerson) {
		t.Fatalf("no person %v", err)
	}
	var field *FieldError
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e0", "u1"); !errors.As(err, &field) || field.Field != "estimateId" {
		t.Fatalf("stale %v", err)
	}
	im, got, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1")
	if err != nil || im.StartedBy != "u1" || got.Status != dataset.StatusCopying || wf.started[0].Mode != "copy" || wf.started[0].Source.Bucket != "noaa-ghcn-pds" {
		t.Fatalf("im %+v v %+v %v", im, got, err)
	}
	v.latest.Status = dataset.StatusCopying
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1"); !errors.Is(err, dataset.ErrBusy) {
		t.Fatalf("twice %v", err)
	}
}

func TestStartCopyErrors(t *testing.T) {
	d, st, v, wf := newDeps()
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1"); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("no version %v", err)
	}
	v.latest = &dataset.Dataset{ID: "weather", Version: 1, Status: dataset.StatusEstimated}
	st.imports["weather"] = Import{Dataset: "weather", Source: "gone", Estimate: &Estimate{ID: "e1"}}
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("source gone %v", err)
	}
	st.imports["weather"] = Import{Dataset: "weather", Source: "noaa", Estimate: &Estimate{ID: "e1"}}
	wf.err = errors.New("sfn down")
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1"); err == nil {
		t.Fatal("want workflow error")
	}
	wf.err, st.err = nil, errors.New("ddb down")
	if _, _, err := StartCopy(context.Background(), d, "weather", 1, "e1", "u1"); err == nil {
		t.Fatal("want store error")
	}
}

type fakeLambda struct {
	in  *lambda.InvokeInput
	out *lambda.InvokeOutput
	err error
}

func (f *fakeLambda) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	f.in = in
	return f.out, f.err
}

func TestLambdaCheckerAsksTheCopier(t *testing.T) {
	f := &fakeLambda{out: &lambda.InvokeOutput{Payload: []byte(`{"check":{"ok":true,"sampleKey":"k","problems":[]}}`)}}
	got, err := LambdaChecker{Client: f, Function: "copier"}.CheckAccess(context.Background(), noaa)
	if err != nil || !got.OK || got.SampleKey != "k" || !strings.Contains(string(f.in.Payload), `"op":"check"`) {
		t.Fatalf("got %+v %v", got, err)
	}
	f.out = &lambda.InvokeOutput{FunctionError: aws.String("Unhandled"), Payload: []byte(`{"errorMessage":"x"}`)}
	if _, err := (LambdaChecker{Client: f}).CheckAccess(context.Background(), noaa); err == nil {
		t.Fatal("want function error")
	}
	f.out = &lambda.InvokeOutput{Payload: []byte(`not json`)}
	if _, err := (LambdaChecker{Client: f}).CheckAccess(context.Background(), noaa); err == nil {
		t.Fatal("want decode error")
	}
	f.err = errors.New("throttled")
	if _, err := (LambdaChecker{Client: f}).CheckAccess(context.Background(), noaa); err == nil {
		t.Fatal("want invoke error")
	}
}

type fakeSfn struct {
	in  *sfn.StartExecutionInput
	err error
}

func (f *fakeSfn) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.in = in
	return &sfn.StartExecutionOutput{}, f.err
}

func TestMachineStartsTheImportWorkflow(t *testing.T) {
	f := &fakeSfn{}
	if err := (Machine{Client: f, Arn: "arn:import"}).StartWorkflow(context.Background(), WorkflowInput{Mode: "list", ID: "weather", Version: 2, Source: noaa}); err != nil {
		t.Fatal(err)
	}
	var in WorkflowInput
	if err := json.Unmarshal([]byte(aws.ToString(f.in.Input)), &in); err != nil || in.Source.Bucket != "noaa-ghcn-pds" || !strings.HasPrefix(aws.ToString(f.in.Name), "weather-2-list-") {
		t.Fatalf("in %+v %v", f.in, err)
	}
	f.err = errors.New("throttled")
	if err := (Machine{Client: f}).StartWorkflow(context.Background(), WorkflowInput{}); err == nil {
		t.Fatal("want error")
	}
}
