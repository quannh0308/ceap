package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type gapQueries struct {
	rows []readout.Row
	err  error
}

func (g gapQueries) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	return g.rows, g.err
}

func gapDeps(piiKey bool, q gapQueries) Deps {
	deps := runDeps(&memRuns{runs: map[string]store.Run{testRunID: finishedRun()}}, &recordingStarter{}, &recordingEvents{})
	ds := confirmedDatasets()
	if piiKey {
		ds.latest.Schema.PIIColumns = []string{"stock_code"}
	}
	deps.Datasets = ds
	deps.Programs = &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1, SpecYAML: specYAML, GapsSQL: gapsSQL}}}
	deps.Readouts = ReadoutDeps{Queries: q}
	return deps
}

func readFirstGap(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	gaps, ok := body["gaps"].([]any)
	if !ok || len(gaps) == 0 {
		t.Fatalf("no gaps in %v", body)
	}
	first, _ := gaps[0].(map[string]any)
	return first
}

func TestGetRunIncludesAPageOfGaps(t *testing.T) {
	rows := []readout.Row{{"0a", "85123A", "description", "true", "auto_fill", "treated", "executed"}, {"0b", "22423", "description", "false", "", "", ""}}
	tests := []struct {
		name, subject string
		pii           bool
	}{{"plain subject", "85123A", false}, {"pii subject", "99999A", true}}
	for _, tt := range tests {
		code, body := serve(t, gapDeps(tt.pii, gapQueries{rows: rows}), http.MethodGet, "/runs/"+testRunID+"?include=gaps&limit=1", "")
		first := readFirstGap(t, body)
		if code != http.StatusOK || first["subject"] != tt.subject || first["kind"] != "auto_fill" || body["nextCursor"] != gap.EncodeCursor("0a") {
			t.Fatalf("%s: %d %v", tt.name, code, body)
		}
	}
	code, body := serve(t, gapDeps(false, gapQueries{rows: rows[:1]}), http.MethodGet, "/runs/"+testRunID+"?include=gaps", "")
	if code != http.StatusOK || body["nextCursor"] != nil || readFirstGap(t, body)["arm"] != "treated" {
		t.Fatalf("%d %v", code, body)
	}
}

func TestGetRunGapErrors(t *testing.T) {
	tests := []struct {
		name, path string
		deps       Deps
		code       int
	}{
		{"bad cursor", "?include=gaps&cursor=%21", gapDeps(false, gapQueries{}), http.StatusBadRequest},
		{"limit too large", "?include=gaps&limit=101", gapDeps(false, gapQueries{}), http.StatusBadRequest},
		{"query fails", "?include=gaps", gapDeps(false, gapQueries{err: dataset.ErrQueryFailed}), http.StatusBadGateway},
	}
	for _, tt := range tests {
		if code, body := serve(t, tt.deps, http.MethodGet, "/runs/"+testRunID+tt.path, ""); code != tt.code {
			t.Errorf("%s: %d %v", tt.name, code, body)
		}
	}
	noProgram := gapDeps(false, gapQueries{})
	noProgram.Programs = &memPrograms{}
	if code, _ := serve(t, noProgram, http.MethodGet, "/runs/"+testRunID+"?include=gaps", ""); code != http.StatusNotFound {
		t.Fatalf("missing program: %d", code)
	}
}

func TestCheckSubjectIsPIIFailsSafe(t *testing.T) {
	s := NewServer(config.Config{Stage: "dev"}, gapDeps(false, gapQueries{}))
	s.deps.Programs = &memPrograms{versions: []program.Version{{ID: "x", SpecYAML: "not: [yaml"}}}
	if mask, err := s.checkSubjectIsPII(context.Background(), "x"); !mask || err != nil {
		t.Fatalf("bad spec: %v %v", mask, err)
	}
	s.deps.Programs = &memPrograms{versions: []program.Version{{ID: "x", SpecYAML: specYAML, GapsSQL: gapsSQL}}}
	s.deps.Datasets = &fakeDatasets{err: errors.New("down")}
	if mask, err := s.checkSubjectIsPII(context.Background(), "x"); !mask || err == nil {
		t.Fatalf("dataset down: %v %v", mask, err)
	}
}

func TestGetDatasetIncludesMaskedColumnProfiles(t *testing.T) {
	ds := confirmedDatasets()
	ds.latest.Schema.PIIColumns = []string{"customer_id"}
	low, top := "a", []dataset.TopValue{{Value: "85123A", Count: 3}}
	profiles := fakeProfiles{columns: []dataset.ColumnProfile{
		{Name: "stock_code", Type: "string", Min: &low, TopValues: top},
		{Name: "customer_id", Type: "string", Min: &low, TopValues: []dataset.TopValue{{Value: "17850", Count: 9}}},
	}}
	code, body := serve(t, Deps{Datasets: ds, Profiles: profiles}, http.MethodGet, "/datasets/online_retail?include=profile", "")
	columns, _ := body["columns"].([]any)
	if code != http.StatusOK || len(columns) != 2 {
		t.Fatalf("%d %v", code, body)
	}
	pii, _ := columns[1].(map[string]any)
	if pii["masked"] != true || pii["min"] != nil || pii["topValues"] != nil {
		t.Fatalf("pii column = %v", pii)
	}
	if _, has := body["rows"]; has {
		t.Fatal("rows must not be returned")
	}
	code, body = serve(t, Deps{Datasets: ds, Profiles: fakeProfiles{err: dataset.ErrQueryFailed}}, http.MethodGet, "/datasets/online_retail?include=profile", "")
	if code != http.StatusBadGateway {
		t.Fatalf("%d %v", code, body)
	}
}
