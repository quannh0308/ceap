package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var errCatalog = errors.New("catalog down")

type fakeCatalog struct {
	datasets  []dataset.Dataset
	programs  []program.Version
	runs      map[string][]store.Run
	err       error
	runsErr   error
	lastLimit int
}

func (f *fakeCatalog) ListDatasets(ctx context.Context, reach access.Reach) ([]dataset.Dataset, error) {
	if f.err != nil {
		return nil, f.err
	}
	return access.Keep(ctx, reach, "catalog_datasets", "read", f.datasets, func(d *dataset.Dataset) access.Object {
		return access.Object{Kind: "dataset", ID: d.ID}
	})
}

func (f *fakeCatalog) ListPrograms(ctx context.Context, reach access.Reach) ([]program.Version, error) {
	if f.err != nil {
		return nil, f.err
	}
	return access.Keep(ctx, reach, "catalog_programs", "read", f.programs, func(v *program.Version) access.Object {
		return access.Object{Kind: "program", ID: v.ID}
	})
}

func (f *fakeCatalog) ListProgramRuns(_ context.Context, id string, limit int) ([]store.Run, error) {
	f.lastLimit = limit
	return f.runs[id], f.runsErr
}

var listStarted = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func newListCatalog() *fakeCatalog {
	return &fakeCatalog{
		datasets: []dataset.Dataset{{ID: "online_retail", Version: 2, Status: dataset.StatusReady, RowCount: 3000, UpdatedAt: time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)}},
		programs: []program.Version{{ID: "review-request", Version: 3, DatasetID: "online_retail"}, {ID: "catalog-fill", Version: 1, DatasetID: "catalog"}},
		runs: map[string][]store.Run{
			"review-request": {{RunID: "r2", Mode: "live", Status: "awaiting_approval", StartedAt: listStarted}},
		},
	}
}

func serveList(t *testing.T, catalog *fakeCatalog, path string) (code int, body map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{}, Deps{Catalog: catalog}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return rec.Code, body
}

func TestListRoutesReturnTheirItems(t *testing.T) {
	tests := []struct {
		path string
		want []any
	}{
		{"/datasets", []any{map[string]any{"id": "online_retail", "version": 2.0, "status": "READY", "rowCount": 3000.0, "updatedAt": "2026-12-09T08:00:00Z", "confirmed": false,
			"note": "Waits for a person to confirm what its columns mean."}}},
		{"/programs", []any{
			map[string]any{"id": "review-request", "version": 3.0, "dataset": "online_retail", "lastRunStatus": "awaiting_approval"},
			map[string]any{"id": "catalog-fill", "version": 1.0, "dataset": "catalog"},
		}},
		{"/programs/review-request/runs", []any{map[string]any{"runId": "r2", "mode": "live", "status": "awaiting_approval", "startedAt": "2026-12-10T09:00:00Z"}}},
		{"/programs/unknown/runs", []any{}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			code, body := serveList(t, newListCatalog(), tt.path)
			if code != http.StatusOK {
				t.Fatalf("status = %d, body = %v", code, body)
			}
			if diff := cmp.Diff(tt.want, body["items"]); diff != "" {
				t.Fatalf("items mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestListProgramRunsUsesPageSize20AndChecksTheLimit(t *testing.T) {
	catalog := newListCatalog()
	serveList(t, catalog, "/programs/review-request/runs")
	if catalog.lastLimit != 20 {
		t.Fatalf("default limit = %d", catalog.lastLimit)
	}
	serveList(t, catalog, "/programs/review-request/runs?limit=5")
	if catalog.lastLimit != 5 {
		t.Fatalf("limit = %d", catalog.lastLimit)
	}
	for _, limit := range []string{"0", "21"} {
		code, body := serveList(t, catalog, "/programs/review-request/runs?limit="+limit)
		if code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Fatalf("limit %s: status = %d, body = %v", limit, code, body)
		}
	}
}

func TestListRoutesReportStoreErrors(t *testing.T) {
	failing := &fakeCatalog{err: errCatalog, runsErr: errCatalog}
	for _, path := range []string{"/datasets", "/programs", "/programs/p/runs"} {
		if code, _ := serveList(t, failing, path); code != http.StatusInternalServerError {
			t.Fatalf("%s: status = %d", path, code)
		}
	}
	runsDown := newListCatalog()
	runsDown.runsErr = errCatalog
	if code, _ := serveList(t, runsDown, "/programs"); code != http.StatusInternalServerError {
		t.Fatalf("programs with runs down: status = %d", code)
	}
}

func TestListDatasetsNamesTheFamilyOfLinkedTables(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	catalog := &fakeCatalog{datasets: []dataset.Dataset{{ID: "shop_orders", UpdatedAt: at}, {ID: "shop_items", UpdatedAt: at}, {ID: "paysim", UpdatedAt: at}}}
	rec := httptest.NewRecorder()
	deps := Deps{Catalog: catalog, Groups: memGroups{"shop_orders": {"shop_items", "gone"}}}
	newTestHandler(config.Config{}, deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/datasets", http.NoBody))
	var body struct {
		Items []struct {
			ID     string            `json:"id"`
			Family map[string]string `json:"family"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	want := map[string]map[string]string{"shop_orders": {"id": "shop_orders", "name": "Shop"}, "shop_items": {"id": "shop_orders", "name": "Shop"}, "paysim": nil}
	for _, it := range body.Items {
		if diff := cmp.Diff(want[it.ID], it.Family); diff != "" {
			t.Fatalf("%s family (-want +got):\n%s", it.ID, diff)
		}
	}
}

func TestAListNoteSaysWhatCEAPFoundOrTheNextStep(t *testing.T) {
	blobs := &memBlobs{items: map[string][]byte{}}
	story, _ := json.Marshal(cube.Story{Format: cube.StoryFormat, Statements: []cube.Statement{{Text: "Rides fell 25.9% from 2011 to 2016. These are matched rides."}}})
	blobs.items["STORY#trips/VERSION#000002"] = story
	s := NewServer(config.Config{}, Deps{Home: HomeDeps{Blobs: blobs}})
	ready := dataset.Schema{Status: dataset.SchemaConfirmed}
	cases := []struct {
		d     dataset.Dataset
		place home.Placement
		want  string
	}{
		{dataset.Dataset{ID: "trips", Version: 2, Status: dataset.StatusReady, RowCount: 9, Schema: ready}, home.Placement{}, "Rides fell 25.9% from 2011 to 2016."},
		{dataset.Dataset{ID: "abort", Status: dataset.StatusFailed}, home.Placement{}, "The load failed: add the file again."},
		{dataset.Dataset{ID: "fin_card", Version: 1, Status: dataset.StatusReady, RowCount: 9, Schema: ready}, home.Placement{Main: "fin_account", Name: "Fin"}, familyNote},
		{dataset.Dataset{ID: "new", Version: 1, Status: dataset.StatusReady, RowCount: 9, Schema: ready}, home.Placement{}, "CEAP builds its summary within the hour."},
	}
	for _, c := range cases {
		if got := strings.TrimPrefix(s.listNote(context.Background(), &c.d, c.place, nil), storyNote); got != c.want {
			t.Errorf("%s: %q, want %q", c.d.ID, got, c.want)
		}
	}
}

// A weather table plans no cube, so its row never promises a summary; a table that fits a shape keeps the promise.
func TestAListNoteNeverPromisesASummaryNoneIsPlannedFor(t *testing.T) {
	cat := newShopCatalog()
	s := NewServer(config.Config{}, Deps{DatasetVersions: cat, Profiles: cat, Home: HomeDeps{Blobs: &memBlobs{items: map[string][]byte{}}}})
	products := cat.sets["shop_products"]
	if got := s.listNote(context.Background(), &products, home.Placement{}, nil); got != noSummary {
		t.Fatalf("products note %q", got)
	}
	orders, items := cat.sets["shop_orders"], cat.sets["shop_items"]
	items.Schema.TimeColumn = "shipping_limit_date"
	cat.sets["shop_items"] = items
	cat.profiles["shop_items"] = append(cat.profiles["shop_items"], pdate("shipping_limit_date", 1100, 0))
	if got := s.listNote(context.Background(), &orders, home.Placement{Main: "shop_orders"}, []*dataset.Dataset{&items}); got == noSummary {
		t.Fatalf("a family whose order lines tell the story got %q", got)
	}
}

// Every family table with no story of its own gets its own line, what one row is and the table it links to, and the
// Data list check finds lines that are filler about another table or the same on several tables.
func TestEachFamilyTableGetsItsOwnLine(t *testing.T) {
	f := &home.Family{Nouns: map[string]string{"shop_lines": "order line"}, Members: []home.Member{{Table: business.Table{Dataset: "shop_lines",
		Notes: &business.Notes{Meaning: map[string]string{"p_ucode_id": "The product code."}}}}},
		Group: business.Group{Links: []business.Link{{From: "shop_lines", To: "shop_goods", Column: "p_ucode_id"}}}}
	if got := describeTable(f, "shop_lines"); got != "One row is one order line; it links to Shop goods by product code." {
		t.Errorf("line %q", got)
	}
	if got := describeTable(f, "shop_goods"); got != "One row is one good; it links to Shop lines by p ucode id." {
		t.Errorf("line %q", got)
	}
	named := &home.Family{Members: []home.Member{{Table: business.Table{Dataset: "bank_cards", Columns: []dataset.ColumnProfile{{Name: "fk_owner_owner_id"}}}},
		{Table: business.Table{Dataset: "bank_owners"}}}}
	if got := describeTable(named, "bank_cards"); got != "One row is one card; it links to Bank owners by its owner id." {
		t.Errorf("named link %q", got)
	}
	if got := describeTable(nil, "shop_places"); got != "One row is one place." {
		t.Errorf("line %q", got)
	}
	sets := []dataset.Dataset{{ID: "shop_lines"}, {ID: "shop_goods"}, {ID: "shop_places"}}
	places := map[string]home.Placement{"shop_lines": {Main: "shop_lines"}, "shop_goods": {Main: "shop_lines"}, "shop_places": {Main: "shop_lines"}}
	hits := dataListHits(sets, places, []string{"What CEAP found is on the Shop goods table.", "Read with the rest.", "Read with the rest."})
	if len(hits["shop_lines"]) != 3 {
		t.Errorf("hits %q", hits)
	}
	if hits := dataListHits(sets, places, []string{"One row is one order line.", "One row is one good.", "One row is one place."}); len(hits["shop_lines"]) != 0 {
		t.Errorf("own lines hit %q", hits)
	}
}

func TestAFamilyMainRowWithItsOwnStoryKeepsIt(t *testing.T) {
	sets := []dataset.Dataset{{ID: "telco_subscribers"}, {ID: "telco_network"}}
	places := map[string]home.Placement{"telco_subscribers": {Main: "telco_subscribers", Name: "Telco"}, "telco_network": {Main: "telco_subscribers", Name: "Telco"}}
	notes := []string{storyNote + "Subscribers churned 26.5%.", storyNote + "By level, 3 values."}
	NewServer(config.Config{}, Deps{}).tableLines(context.Background(), sets, places, notes)
	if notes[0] != "Subscribers churned 26.5%." || notes[1] != "By level, 3 values." {
		t.Fatalf("notes %q", notes)
	}
}
