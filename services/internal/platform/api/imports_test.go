package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

type memSources struct {
	sources map[string]source.Source
	imports map[int]source.Import
}

func (m *memSources) PutSource(_ context.Context, s source.Source) error {
	m.sources[s.ID] = s
	return nil
}

func (m *memSources) GetSource(_ context.Context, id string) (source.Source, error) {
	s, ok := m.sources[id]
	if !ok {
		return s, source.ErrNotFound
	}
	return s, nil
}

func (m *memSources) PutCheck(_ context.Context, id string, c source.Check) error {
	s := m.sources[id]
	s.Check = &c
	m.sources[id] = s
	return nil
}

func (m *memSources) PutImport(_ context.Context, im source.Import) error {
	m.imports[im.Version] = im
	return nil
}

func (m *memSources) GetImport(_ context.Context, _ string, v int) (source.Import, error) {
	return m.imports[v], nil
}

func (m *memSources) MarkImportStarted(context.Context, string, int, string, string) error {
	return nil
}

type okAccess struct{}

func (okAccess) CheckAccess(context.Context, source.Source) (source.Check, error) {
	return source.Check{OK: true, CheckedAt: fixedNow, SampleKey: "csv/by_year/1800.csv"}, nil
}

type noopWorkflow struct{ modes []string }

func (w *noopWorkflow) StartWorkflow(_ context.Context, in source.WorkflowInput) error {
	w.modes = append(w.modes, in.Mode)
	return nil
}

func importDeps(latest *dataset.Dataset) (Deps, *memSources, *noopWorkflow) {
	m := &memSources{sources: map[string]source.Source{}, imports: map[int]source.Import{}}
	wf := &noopWorkflow{}
	st := source.Stage{Region: "us-east-1", OpenBuckets: []source.OpenBucket{{Bucket: "noaa-ghcn-pds", Region: "us-east-1"}}, SourceAccounts: []string{"111122223333"}, CopierRole: "arn:aws:iam::945304529654:role/ceap-dev-copier"}
	deps := Deps{Datasets: &fakeDatasets{latest: latest}, Imports: ImportDeps{Deps: source.Deps{Store: m, Checker: okAccess{}, Workflow: wf, Stage: st}},
		Person: func(context.Context) string { return "u1" }}
	deps.Imports.Datasets = deps.Datasets
	return deps, m, wf
}

func TestSourceRoutesRegisterReadAndCheck(t *testing.T) {
	deps, _, _ := importDeps(nil)
	code, body := serve(t, deps, http.MethodPost, "/sources", `{"id":"acme","kind":"s3","target":"ingest","bucket":"acme-data","prefix":"orders/","access":"bucket-policy","ownerAccount":"111122223333"}`)
	if code != http.StatusCreated || body["unit"] != "u_root" || body["region"] != "us-east-1" || body["policy"] == nil {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodPost, "/sources/acme/check", ""); code != http.StatusOK || body["check"].(map[string]any)["ok"] != true {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodGet, "/sources/acme", ""); code != http.StatusOK || body["check"] == nil || body["access"] != "bucket-policy" {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodGet, "/sources/ghost", ""); code != http.StatusNotFound {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodPost, "/sources", `{"id":"tlc","kind":"s3","target":"ingest","bucket":"nyc-tlc","access":"open"}`); code != http.StatusBadRequest {
		t.Fatalf("%d %v", code, body)
	}
}

func TestImportRoutesListThenStartTheSeenEstimate(t *testing.T) {
	deps, m, wf := importDeps(nil)
	m.sources["noaa"] = source.Source{ID: "noaa", Kind: source.KindS3, Target: source.TargetIngest, Bucket: "noaa-ghcn-pds", Prefix: "csv/by_year/", Access: source.AccessOpen}
	code, body := serve(t, deps, http.MethodPost, "/datasets/weather/imports", `{"source":"noaa"}`)
	if code != http.StatusAccepted || body["status"] != "LISTING" || body["version"] != 1.0 || wf.modes[0] != "list" {
		t.Fatalf("%d %v", code, body)
	}
	deps.Datasets = &fakeDatasets{latest: &dataset.Dataset{ID: "weather", Version: 1, Status: dataset.StatusEstimated, Format: dataset.FormatCSV}}
	deps.Imports.Datasets = deps.Datasets
	m.imports[1] = source.Import{Dataset: "weather", Version: 1, Source: "noaa", Estimate: &source.Estimate{ID: "e1", Objects: 2, Bytes: 9, USD: 0.01, Inputs: []string{"2 objects"}}}
	code, body = serve(t, deps, http.MethodGet, "/datasets/weather/imports/1", "")
	if code != http.StatusOK || body["format"] != "csv" || body["estimate"].(map[string]any)["id"] != "e1" {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodPost, "/datasets/weather/imports/1/start", `{"estimateId":"e0"}`); code != http.StatusBadRequest {
		t.Fatalf("%d %v", code, body)
	}
	code, body = serve(t, deps, http.MethodPost, "/datasets/weather/imports/1/start", `{"estimateId":"e1"}`)
	if code != http.StatusAccepted || body["status"] != "COPYING" || body["startedBy"] != "u1" || wf.modes[1] != "copy" {
		t.Fatalf("%d %v", code, body)
	}
}

func TestImportRoutesWithoutTheWorkflow(t *testing.T) {
	for _, r := range [][2]string{{http.MethodPost, "/sources"}, {http.MethodGet, "/sources/x1"}, {http.MethodPost, "/sources/x1/check"}, {http.MethodPost, "/datasets/w1/imports"}, {http.MethodGet, "/datasets/w1/imports/1"}, {http.MethodPost, "/datasets/w1/imports/1/start"}} {
		if code, body := serve(t, Deps{}, r[0], r[1], `{"id":"x1","kind":"s3","target":"ingest","source":"x1","estimateId":"e"}`); code != http.StatusInternalServerError {
			t.Errorf("%s %s: %d %v", r[0], r[1], code, body)
		}
	}
}
