package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

type memPins struct {
	mu    sync.Mutex
	items map[string][]byte
}

func (m *memPins) PutPin(_ context.Context, id string, body []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; ok {
		return pin.ErrExists
	}
	m.items[id] = body
	return nil
}

func (m *memPins) GetPin(_ context.Context, id string) (body []byte, found bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, found = m.items[id]
	return body, found, nil
}

type pinQueries struct {
	*homeQueries
	rows [][]string
	ran  *[]string
}

var ranMu sync.Mutex

func (p pinQueries) RunQueryID(_ context.Context, sql string) (rows [][]string, queryID string, err error) {
	ranMu.Lock()
	defer ranMu.Unlock()
	if p.ran != nil {
		*p.ran = append(*p.ran, sql)
	}
	return p.rows, "q-1", nil
}

func newPipelineFixture(t *testing.T) (homeFixture, *memPins) {
	t.Helper()
	h, _ := newBrainFixture()
	h.storeRollup(t)
	pins := &memPins{items: map[string][]byte{}}
	h.deps.Pins = pins
	recipe, _ := json.Marshal(map[string]any{"data": []pin.Read{{Dataset: "shop_orders", Version: 1, Snapshot: "51"}}, "features": []string{"price"}})
	st := brain.State{Status: brain.StateReady, LearnedAt: "2026-12-14T10:00:00Z", Models: []brain.Model{
		{Name: brain.Repurchase, State: "champion", Version: 2, Examples: 900, Positives: 40, Recipe: recipe, Scores: &brain.Scores{}}}}
	raw, _ := json.Marshal(st)
	h.blobs.items[brain.Key("shop_orders")+"/"+brain.LatestSK] = raw
	return h, pins
}

func TestGetPipelineDrawsBothLoopsWithPinnedCounts(t *testing.T) {
	h, pins := newPipelineFixture(t)
	code, body := serve(t, h.deps, http.MethodGet, "/families/shop_orders/pipeline", "")
	if code != http.StatusOK {
		t.Fatalf("code %d body %v", code, body)
	}
	cold, prod := body["coldStart"].([]any), body["production"].([]any)
	if len(cold) != 8 || len(prod) != 5 || body["lineage"].(map[string]any)["model"] != "repurchase@shop_orders" {
		t.Fatalf("cold %d prod %d lineage %v", len(cold), len(prod), body["lineage"])
	}
	ingest := cold[1].(map[string]any)
	if ingest["state"] != "done" || !strings.HasPrefix(ingest["text"].(string), "5 tables ready") {
		t.Fatalf("ingest %v", ingest)
	}
	id := ingest["counts"].([]any)[0].(map[string]any)["pin"].(string)
	code, p := serve(t, h.deps, http.MethodGet, "/pins/"+id, "")
	if code != http.StatusOK || p["kind"] != "derived" || len(p["inputs"].([]any)) != 5 {
		t.Fatalf("code %d pin %v", code, p)
	}
	input := p["inputs"].([]any)[0].(string)
	if _, job := serve(t, h.deps, http.MethodGet, "/pins/"+input, ""); job["job"] != "ingest" || job["links"].([]any)[0].(map[string]any)["to"] != "/data/shop_orders/details/tables" {
		t.Fatalf("job pin %v", job)
	}
	if len(pins.items) < 20 {
		t.Fatalf("only %d pins", len(pins.items))
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/pins/"+strings.Repeat("a", 64), ""); code != http.StatusNotFound {
		t.Fatalf("missing pin %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/pins/"+id+"/rerun", ""); code != http.StatusConflict {
		t.Fatalf("a stage with no query runner cannot rerun: %d", code)
	}
}

func TestRerunPinRunsTheSameSQLOnTheStoredSnapshot(t *testing.T) {
	h, pins := newPipelineFixture(t)
	q := pinQueries{homeQueries: h.queries, rows: [][]string{{"1000"}}}
	h.deps.Readouts.Queries = q
	w := &pin.Writer{Store: pins, Runner: q, Now: func() time.Time { return fixedNow }}
	p, err := w.Run(context.Background(), "orders", `SELECT count(*) FROM "ds_shop_orders"`, []pin.Read{{Dataset: "shop_orders", Version: 1, Snapshot: "51"}})
	if err != nil {
		t.Fatal(err)
	}
	code, body := serve(t, h.deps, http.MethodPost, "/pins/"+p.ID+"/rerun", "")
	if code != http.StatusOK || body["same"] != true {
		t.Fatalf("code %d body %v", code, body)
	}
	job, _ := w.Job(context.Background(), "rows", "ingest", "shop_orders@1", "rows", nil, nil, 1)
	if code, _ := serve(t, h.deps, http.MethodPost, "/pins/"+job.ID+"/rerun", ""); code != http.StatusBadRequest {
		t.Fatalf("a job pin does not run again: %d", code)
	}
}

func TestLineageSearchAndCapabilities(t *testing.T) {
	h, _ := newPipelineFixture(t)
	code, body := serve(t, h.deps, http.MethodGet, "/lineage?model=repurchase@shop_orders", "")
	if code != http.StatusOK || body["nodes"].([]any)[0].(map[string]any)["label"] != "shop_orders, version 1" {
		t.Fatalf("code %d lineage %v", code, body)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/lineage?model=nothing@shop_orders", ""); code != http.StatusNotFound {
		t.Fatalf("missing model %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/lineage?model=nofamily", ""); code != http.StatusBadRequest {
		t.Fatalf("bad ref %d", code)
	}
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = []byte(`["shop_orders"]`)
	h.deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{{ID: "shop_orders"}, {ID: "paysim"}}, programs: []program.Version{{ID: "review-request", DatasetID: "shop_orders"}}}
	_, body = serve(t, h.deps, http.MethodGet, "/search?q=shop", "")
	if items := body["items"].([]any); len(items) != 2 || items[1].(map[string]any)["kind"] != "model" {
		t.Fatalf("search %v", items)
	}
	_, body = serve(t, h.deps, http.MethodGet, "/search?q=review", "")
	if items := body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["note"] != "on shop_orders" {
		t.Fatalf("search %v", items)
	}
	_, body = serve(t, h.deps, http.MethodGet, "/search?q=repurchase", "")
	if items := body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["to"] != "/data/shop_orders/brain" {
		t.Fatalf("search %v", items)
	}
	_, body = serve(t, h.deps, http.MethodGet, "/about/capabilities", "")
	if items := body["items"].([]any); len(items) != 13 || items[2].(map[string]any)["capability"] != "built" {
		t.Fatalf("capabilities %v", items)
	}
}

func TestDataHomeNumbersCarryPins(t *testing.T) {
	h, pins := newPipelineFixture(t)
	_, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/home", "")
	for _, hl := range body["headline"].([]any) {
		id, _ := hl.(map[string]any)["pin"].(string)
		if _, ok := pins.items[id]; !ok {
			t.Fatalf("headline %v has no stored pin", hl)
		}
	}
	for _, a := range body["actions"].([]any) {
		if _, ok := pins.items[a.(map[string]any)["evidencePin"].(string)]; !ok {
			t.Fatalf("action %v has no stored pin", a)
		}
	}
}

func TestTableRowsAreSQLPinsCountedOncePerVersion(t *testing.T) {
	h, pins := newPipelineFixture(t)
	var ran []string
	h.deps.Readouts.Queries = pinQueries{homeQueries: h.queries, rows: [][]string{{"1000"}}, ran: &ran}
	_, body := serve(t, h.deps, http.MethodGet, "/families/shop_orders/pipeline", "")
	tables := body["coldStart"].([]any)[1].(map[string]any)["counts"].([]any)[0].(map[string]any)["pin"].(string)
	var derived pin.Pin
	if err := json.Unmarshal(pins.items[tables], &derived); err != nil || len(derived.Inputs) != 5 {
		t.Fatalf("derived %+v %v", derived, err)
	}
	var rows pin.Pin
	if err := json.Unmarshal(pins.items[derived.Inputs[0]], &rows); err != nil || rows.Kind != pin.KindSQL || !strings.Contains(rows.SQL, "WHERE _dataset_version = 1") {
		t.Fatalf("rows pin %+v %v", rows, err)
	}
	if n := len(ran); n != 10 {
		t.Fatalf("5 tables need a snapshot and a count each, ran %d", n)
	}
	serve(t, h.deps, http.MethodGet, "/families/shop_orders/pipeline", "")
	if len(ran) != 10 {
		t.Fatalf("a second read runs no query, ran %d", len(ran))
	}
}

func TestEveryPipelineStepCardSaysWhoStartsItAndWhenItRuns(t *testing.T) {
	h, _ := newPipelineFixture(t)
	_, body := serve(t, h.deps, http.MethodGet, "/families/shop_orders/pipeline", "")
	for _, loop := range []string{"coldStart", "production"} {
		for _, c := range body[loop].([]any) {
			card := c.(map[string]any)
			runs, ok := card["runs"].(map[string]any)
			if !ok || runs["starts"] == "" || !strings.HasPrefix(runs["words"].(string), "Runs ") {
				t.Errorf("%s step %v has no run line: %v", loop, card["name"], card["runs"])
			}
		}
	}
}

func TestSearchFindsAFamilyByItsRowNounAndItsAcceptedModels(t *testing.T) {
	h, _ := newPipelineFixture(t)
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = []byte(`["shop_orders"]`)
	h.blobs.items[brain.Key("shop_orders")+"/"+brain.OutcomesSK] = []byte(`["taxi-tip"]`)
	ready := dataset.Dataset{ID: "shop_orders", Status: dataset.StatusReady, Schema: dataset.Schema{Status: dataset.SchemaConfirmed}}
	h.deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{ready}}
	_, body := serve(t, h.deps, http.MethodGet, "/search?q=taxi", "")
	if items := body["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != "taxi-tip@shop_orders" {
		t.Fatalf("search %v", items)
	}
	s := NewServer(config.Config{}, h.deps)
	words, err := s.searchFamilies(context.Background(), access.Reach{}, []dataset.Dataset{ready}, &[]gen.SearchHit{})
	if err != nil || words["shop_orders"] == "" {
		t.Fatalf("words %v %v", words, err)
	}
}
