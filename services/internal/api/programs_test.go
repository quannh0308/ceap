package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/app"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
	"github.com/quannh0308/ceap/services/internal/program"
)

const (
	specYAML = `program: catalog-fill
dataset: online_retail
gaps: gaps.sql
subject: stock_code
actions: [{ kind: enrich }]
holdout: 0.1
success: time_to_fix
`
	gapsSQL = "SELECT stock_code AS subject, 'description' AS field FROM {{dataset}}"
)

type memPrograms struct {
	versions []program.Version
	putErr   error
}

func (m *memPrograms) PutProgramVersion(_ context.Context, v program.Version) error {
	if m.putErr != nil {
		return m.putErr
	}
	m.versions = append(m.versions, v)
	return nil
}

func (m *memPrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	if len(m.versions) == 0 {
		return program.Version{}, program.ErrProgramNotFound
	}
	return m.versions[len(m.versions)-1], nil
}

func (m *memPrograms) GetProgramVersion(_ context.Context, _ string, version int) (program.Version, error) {
	if version > len(m.versions) {
		return program.Version{}, program.ErrProgramNotFound
	}
	return m.versions[version-1], nil
}

func confirmedDatasets() *fakeDatasets {
	return &fakeDatasets{latest: &dataset.Dataset{ID: "online_retail", Version: 1, Status: dataset.StatusReady, Schema: dataset.Schema{
		Status: dataset.SchemaConfirmed, EntityKey: []string{"stock_code"},
	}}}
}

func programDeps(st *memPrograms, ds *fakeDatasets) Deps {
	return Deps{
		Datasets: ds, Programs: st, Profiles: fakeProfiles{columns: []dataset.ColumnProfile{{Name: "stock_code", Type: "string"}}},
		Actor: func(context.Context) string { return "user-sub" },
	}
}

func submission(spec, sql string) string {
	body, _ := json.Marshal(map[string]string{"specYaml": spec, "gapsSql": sql})
	return string(body)
}

func TestPostProgramsCreatesThenReturnsTheSameVersion(t *testing.T) {
	st := &memPrograms{}
	code, body := serve(t, programDeps(st, confirmedDatasets()), http.MethodPost, "/programs", submission(specYAML, gapsSQL))
	hash := program.HashBundle(program.Bundle{SpecYAML: specYAML, GapsSQL: gapsSQL})
	want := map[string]any{
		"id": "catalog-fill", "version": 1.0, "hash": hash,
		"warnings": []any{map[string]any{"path": "actions[0].kind", "message": "enrich has no executor yet; runs skip this action until one ships"}},
	}
	if diff := cmp.Diff(want, body); code != http.StatusCreated || diff != "" {
		t.Fatalf("status %d, body mismatch (-want +got):\n%s", code, diff)
	}
	code, body = serve(t, programDeps(st, confirmedDatasets()), http.MethodPost, "/programs", submission(specYAML, gapsSQL))
	if diff := cmp.Diff(want, body); code != http.StatusOK || diff != "" || len(st.versions) != 1 {
		t.Fatalf("status %d, stored %d, body mismatch (-want +got):\n%s", code, len(st.versions), diff)
	}
}

func TestPostProgramsErrors(t *testing.T) {
	unconfirmed := &fakeDatasets{latest: &dataset.Dataset{Version: 1, Status: dataset.StatusReady}}
	tests := []struct {
		name string
		st   *memPrograms
		ds   *fakeDatasets
		body string
		code int
		want string
	}{
		{"invalid", &memPrograms{}, confirmedDatasets(), submission(strings.Replace(specYAML, "0.1", "0.9", 1), "SELECT 1"), 400, "invalid_program"},
		{"bad json", &memPrograms{}, confirmedDatasets(), "{", 400, "invalid_request"},
		{"too large", &memPrograms{}, confirmedDatasets(), submission(specYAML, strings.Repeat("a", program.MaxGapsSQLBytes+1)), 413, "too_large"},
		{"job outside stage", &memPrograms{}, confirmedDatasets(), submission(strings.Replace(specYAML, "{ kind: enrich }", "{ kind: fix, job: ceap-prod-load, max_attempts: 1 }", 1), gapsSQL), 422, "job_not_allowed"},
		{"not confirmed", &memPrograms{}, unconfirmed, submission(specYAML, gapsSQL), 409, "schema_not_confirmed"},
		{"conflict", &memPrograms{putErr: program.ErrVersionConflict}, confirmedDatasets(), submission(specYAML, gapsSQL), 409, "version_conflict"},
		{"store down", &memPrograms{putErr: errors.New("boom")}, confirmedDatasets(), submission(specYAML, gapsSQL), 500, "internal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := serve(t, programDeps(tt.st, tt.ds), http.MethodPost, "/programs", tt.body)
			if code != tt.code || body["code"] != tt.want || len(tt.st.versions) > 0 {
				t.Fatalf("status %d, body %v, stored %d", code, body, len(tt.st.versions))
			}
		})
	}
}

func TestPostProgramsListsEveryProblem(t *testing.T) {
	spec := strings.Replace(specYAML, "0.1", "0.9", 1)
	code, body := serve(t, programDeps(&memPrograms{}, confirmedDatasets()), http.MethodPost, "/programs", submission(spec, "SELECT 1"))
	want := map[string]any{
		"code": "invalid_program", "message": "2 problems",
		"details": []any{
			map[string]any{"path": "gaps", "message": "must read the dataset through {{dataset}}"},
			map[string]any{"path": "holdout", "message": "must be between 0.01 and 0.5"},
		},
	}
	if diff := cmp.Diff(want, body); code != http.StatusBadRequest || diff != "" {
		t.Fatalf("status %d, body mismatch (-want +got):\n%s", code, diff)
	}
}

func TestPostProgramsNeedsAnActor(t *testing.T) {
	deps := programDeps(&memPrograms{}, confirmedDatasets())
	deps.Actor = func(context.Context) string { return "" }
	if code, body := serve(t, deps, http.MethodPost, "/programs", submission(specYAML, gapsSQL)); code != http.StatusUnauthorized {
		t.Fatalf("status %d, body %v", code, body)
	}
}

func TestGetProgram(t *testing.T) {
	v1 := program.Version{ID: "catalog-fill", Version: 1, Hash: "sha256:1", SpecYAML: specYAML, GapsSQL: gapsSQL, DatasetID: "online_retail", CreatedBy: "u", CreatedAt: fixedNow}
	v2 := v1
	v2.Version, v2.Hash = 2, "sha256:2"
	deps := programDeps(&memPrograms{versions: []program.Version{v1, v2}}, nil)
	tests := []struct {
		path string
		code int
		want any
	}{
		{"/programs/catalog-fill", 200, 2.0},
		{"/programs/catalog-fill?version=1", 200, 1.0},
		{"/programs/catalog-fill?version=3", 404, "program_not_found"},
		{"/programs/catalog-fill?version=0", 400, "invalid_request"},
		{"/programs/catalog-fill?version=x", 400, "invalid_request"},
	}
	for _, tt := range tests {
		code, body := serve(t, deps, http.MethodGet, tt.path, "")
		got := body["version"]
		if code != 200 {
			got = body["code"]
		}
		if code != tt.code || got != tt.want {
			t.Fatalf("%s: status %d, body %v", tt.path, code, body)
		}
	}
	_, body := serve(t, deps, http.MethodGet, "/programs/catalog-fill?version=1", "")
	want := map[string]any{
		"id": "catalog-fill", "version": 1.0, "hash": "sha256:1", "specYaml": specYAML, "gapsSql": gapsSQL,
		"datasetId": "online_retail", "createdBy": "u", "createdAt": "2026-12-10T10:00:00Z",
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatalf("body mismatch (-want +got):\n%s", diff)
	}
	if code, body := serve(t, programDeps(&memPrograms{}, nil), http.MethodGet, "/programs/none", ""); code != 404 || body["code"] != "program_not_found" {
		t.Fatalf("status %d, body %v", code, body)
	}
}

type fakeDrafter struct {
	text string
	err  error
}

func (f fakeDrafter) DraftSpec(context.Context, llm.Prompt) (llm.DraftReply, error) {
	return llm.DraftReply{Text: f.text}, f.err
}

type fakeSampler struct{}

func (fakeSampler) SampleRows(context.Context, dataset.Dataset, int) (dataset.Sample, error) {
	return dataset.Sample{Columns: []string{"stock_code"}, Rows: [][]string{{"85123A"}}}, nil
}

func draftDeps(st *memPrograms, ds *fakeDatasets, d fakeDrafter) Deps {
	deps := programDeps(st, ds)
	deps.Sampler, deps.Drafter, deps.Templates = fakeSampler{}, d, app.OpenTemplates(apps.Catalog)
	return deps
}

func TestPostProgramDraftFromTemplate(t *testing.T) {
	st := &memPrograms{}
	code, body := serve(t, draftDeps(st, confirmedDatasets(), fakeDrafter{}), http.MethodPost, "/programs/draft", `{"datasetId":"online_retail","template":"catalog-fill"}`)
	if code != http.StatusOK || len(st.versions) > 0 {
		t.Fatalf("status %d, stored %d, body %v", code, len(st.versions), body)
	}
	if !strings.Contains(body["specYaml"].(string), "subject: stock_code") || len(body["problems"].([]any)) != 0 || len(body["warnings"].([]any)) != 0 {
		t.Fatalf("body %v", body)
	}
}

func TestPostProgramDraftFromGoal(t *testing.T) {
	text := "```yaml\n" + specYAML + "```\n```sql\n" + gapsSQL + "\n```"
	code, body := serve(t, draftDeps(&memPrograms{}, confirmedDatasets(), fakeDrafter{text: text}), http.MethodPost, "/programs/draft", `{"datasetId":"online_retail","goal":"fill descriptions"}`)
	if code != http.StatusOK || body["gapsSql"] != gapsSQL+"\n" {
		t.Fatalf("status %d, body %v", code, body)
	}
}

func TestPostProgramDraftErrors(t *testing.T) {
	goal := `{"datasetId":"online_retail","goal":"fill descriptions"}`
	unconfirmed := &fakeDatasets{latest: &dataset.Dataset{Version: 1, Status: dataset.StatusReady}}
	tests := []struct {
		name string
		ds   *fakeDatasets
		d    fakeDrafter
		body string
		code int
		want string
	}{
		{"both", confirmedDatasets(), fakeDrafter{}, `{"datasetId":"online_retail","template":"catalog-fill","goal":"x"}`, 400, "invalid_request"},
		{"no body", confirmedDatasets(), fakeDrafter{}, ``, 400, "invalid_request"},
		{"missing dataset", &fakeDatasets{}, fakeDrafter{}, goal, 404, "not_found"},
		{"not confirmed", unconfirmed, fakeDrafter{}, goal, 409, "schema_not_confirmed"},
		{"unparseable", confirmedDatasets(), fakeDrafter{text: "sorry"}, goal, 502, "draft_failed"},
		{"llm down", confirmedDatasets(), fakeDrafter{err: llm.ErrUnavailable}, goal, 503, "llm_unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := serve(t, draftDeps(&memPrograms{}, tt.ds, tt.d), http.MethodPost, "/programs/draft", tt.body)
			if code != tt.code || body["code"] != tt.want {
				t.Fatalf("status %d, body %v", code, body)
			}
		})
	}
}
