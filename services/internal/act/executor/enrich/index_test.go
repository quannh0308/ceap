package enrich

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func indexFixture() (*fixture, Indexer, *app.ConnectorLink) {
	f := newFixture()
	f.deps.Profiles = fakeProfiles{cols: []string{"stock_code", "catalog_text", "owner_email"}}
	f.deps.Datasets = fakeDatasets{ds: dataset.Dataset{ID: "retail_catalog", Version: 3, Status: dataset.StatusReady,
		Schema: dataset.Schema{EntityKey: []string{"stock_code"}, PIIColumns: []string{"owner_email"}}}}
	x := Indexer{
		Rows: f.rows, Datasets: f.deps.Datasets.(fakeDatasets), Profiles: f.deps.Profiles, Apps: f.deps.Apps, Catalog: "cat",
		Kinds: func(appID, name string) string {
			if appID == "rag-enrich" && name == "index" {
				return app.ConnectorIndex
			}
			return ""
		},
	}
	link := &app.ConnectorLink{
		DatasetID: "retail_catalog", AppID: "rag-enrich", Name: "index", Target: app.Target{Runtime: app.TargetLambda, Name: "ceap-dev-app-rag-enrich"},
		Config: map[string]string{KeyProgram: "catalog-fill-grounded", KeyTextColumns: "catalog_text"},
	}
	return f, x, link
}

func TestBuildDocumentsJoinsDistinctTextPerSourceAndDropsPII(t *testing.T) {
	rows := [][]string{
		{"85123A", "White heart holder", "ann@example.org"},
		{"85123A", "White heart holder", "bob@example.org"},
		{"85123A", "Mail ann@example.org for packs of 32", ""},
		{"", "orphan", ""},
		{"22142", " ", ""},
	}
	got := BuildDocuments(rows, []string{"catalog_text", "owner_email"}, []string{"owner_email"})
	if len(got) != 1 || got[0].SourceID != "85123A" {
		t.Fatalf("docs %+v", got)
	}
	if got[0].Text != "catalog_text: White heart holder catalog_text: Mail [personal data] for packs of 32" {
		t.Fatalf("text %q", got[0].Text)
	}
	one := BuildDocuments([][]string{{"1", "Zinc box"}}, []string{"catalog_text"}, nil)
	if one[0].Text != "Zinc box" {
		t.Fatalf("one column %+v", one)
	}
}

func TestIndexSourceSendsBatchesToTheAppsIndex(t *testing.T) {
	f, x, link := indexFixture()
	for i := range 250 {
		f.rows.docs = append(f.rows.docs, []string{fmt.Sprintf("s%03d", i), "text", ""})
	}
	if !x.Handles("rag-enrich", "index") || x.Handles("csv-url-connector", "daily") {
		t.Fatal("handles")
	}
	run := x.IndexSource(context.Background(), link, app.ConnectorRun{RunID: "r1"})
	if run.Status != RunIndexed || run.Version != 3 || !strings.HasPrefix(run.Reason, "250 sources indexed") {
		t.Fatalf("run %+v", run)
	}
	reqs := f.app.requests
	if len(reqs) != 2 || reqs[0].ActionID != "r1-0" || reqs[1].ActionID != "r1-1" || reqs[0].Gap["index"] != "ceap-dev-catalog-fill-grounded" || f.app.badSig {
		t.Fatalf("requests %+v", reqs)
	}
	if !strings.Contains(f.rows.queries[0], `"cat"."ceap"."ds_retail_catalog"`) || !strings.Contains(f.rows.queries[0], `CAST("stock_code" AS varchar)`) {
		t.Fatalf("query %s", f.rows.queries[0])
	}
}

func TestIndexSourceFailsWithAReason(t *testing.T) {
	cases := map[string]func(f *fixture, x *Indexer, link *app.ConnectorLink){
		"no program":     func(_ *fixture, _ *Indexer, l *app.ConnectorLink) { delete(l.Config, KeyProgram) },
		"no text":        func(_ *fixture, _ *Indexer, l *app.ConnectorLink) { delete(l.Config, KeyTextColumns) },
		"unknown column": func(_ *fixture, _ *Indexer, l *app.ConnectorLink) { l.Config[KeyTextColumns] = "catalog_text, nope" },
		"not ready": func(_ *fixture, x *Indexer, _ *app.ConnectorLink) {
			x.Datasets = fakeDatasets{ds: dataset.Dataset{ID: "retail_catalog", Status: dataset.StatusIngesting}}
		},
		"dataset error": func(_ *fixture, x *Indexer, _ *app.ConnectorLink) { x.Datasets = fakeDatasets{err: errBoom} },
		"query error":   func(f *fixture, _ *Indexer, _ *app.ConnectorLink) { f.rows.err = errBoom },
		"app failure": func(f *fixture, _ *Indexer, _ *app.ConnectorLink) {
			f.rows.docs = [][]string{{"a", "t"}}
			f.app.fail = true
		},
		"no key": func(f *fixture, x *Indexer, _ *app.ConnectorLink) {
			f.rows.docs = [][]string{{"a", "t"}}
			x.Apps.Secrets = fakeSecrets{err: errBoom}
		},
		"bad reply": func(f *fixture, _ *Indexer, _ *app.ConnectorLink) {
			f.rows.docs = [][]string{{"a", "t"}}
			f.app.reply = `{"contract":1,"status":"sent","result":[1]}`
		},
	}
	for name, edit := range cases {
		f, x, link := indexFixture()
		edit(f, &x, link)
		if run := x.IndexSource(context.Background(), link, app.ConnectorRun{RunID: "r1"}); run.Status != app.RunFailed || run.Reason == "" {
			t.Errorf("%s: run %+v", name, run)
		}
	}
}
