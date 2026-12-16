package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type memDocs struct{ *memBlobs }

func (m memDocs) PutOnce(ctx context.Context, pk, sk string, body []byte, at time.Time) error {
	if _, ok, _ := m.GetBlob(ctx, pk, sk); ok {
		return store.ErrVersionExists
	}
	return m.PutBlob(ctx, pk, sk, body, at)
}

type memTrail struct {
	mu    sync.Mutex
	items map[string][]byte
}

func (m *memTrail) PutEntry(_ context.Context, pk, sk string, body []byte, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[pk+"|"+sk]; ok {
		return audit.ErrExists
	}
	m.items[pk+"|"+sk] = body
	return nil
}

func (m *memTrail) ListUnitEntries(_ context.Context, units []string, _ string, limit int) (bodies [][]byte, last string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := []string{}
	for k, b := range m.items {
		var e audit.Entry
		if json.Unmarshal(b, &e) == nil && slices.Contains(units, e.Unit) {
			keys = append(keys, k)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	for _, k := range keys[:min(limit, len(keys))] {
		bodies = append(bodies, m.items[k])
	}
	return bodies, "", nil
}

func (m *memTrail) ListEntries(_ context.Context, pk, _ string, limit int) (bodies [][]byte, last string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := []string{}
	for k := range m.items {
		if strings.HasPrefix(k, pk+"|") {
			keys = append(keys, k)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	for _, k := range keys[:min(limit, len(keys))] {
		bodies = append(bodies, m.items[k])
	}
	return bodies, "", nil
}

type memArchive map[string][]byte

func (m memArchive) PutArchive(_ context.Context, key string, body []byte) error {
	m[key] = body
	return nil
}

func newWorkbenchFixture(t *testing.T) (homeFixture, *memTrail) {
	t.Helper()
	h, _ := newPipelineFixture(t)
	trail := &memTrail{items: map[string][]byte{}}
	h.deps.Docs, h.deps.Trail = memDocs{&memBlobs{items: map[string][]byte{}}}, trail
	h.deps.Person = func(context.Context) string { return "sub-1" }
	return h, trail
}

func TestMemoIsMadeSharedRefreshedAndAudited(t *testing.T) {
	h, trail := newWorkbenchFixture(t)
	code, m := serve(t, h.deps, http.MethodPost, "/memos", `{"source":{"kind":"model","family":"shop_orders","id":"repurchase"}}`)
	if code != http.StatusCreated || m["id"] != "shop-orders-repurchase" || len(m["parts"].([]any)) != 6 || m["words"] != "ceap" {
		t.Fatalf("code %d memo %v", code, m)
	}
	if code, list := serve(t, h.deps, http.MethodGet, "/memos", ""); code != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("list %d %v", code, list)
	}
	code, shared := serve(t, h.deps, http.MethodPut, "/memos/shop-orders-repurchase", `{"action":"share"}`)
	if code != http.StatusOK || shared["state"] != "shared" {
		t.Fatalf("share %d %v", code, shared)
	}
	code, fresh := serve(t, h.deps, http.MethodPut, "/memos/shop-orders-repurchase", `{"action":"refresh"}`)
	if code != http.StatusOK || fresh["version"] != 2.0 || fresh["state"] != "shared" {
		t.Fatalf("refresh %d %v", code, fresh)
	}
	if code, old := serve(t, h.deps, http.MethodGet, "/memos/shop-orders-repurchase?version=1", ""); code != http.StatusOK || old["version"] != 1.0 || old["versions"] != 2.0 {
		t.Fatalf("old %d %v", code, old)
	}
	serve(t, h.deps, http.MethodPut, "/memos/shop-orders-repurchase", `{"action":"decide","decision":"approve"}`)
	serve(t, h.deps, http.MethodPut, "/memos/shop-orders-repurchase", `{"action":"export"}`)
	code, trailBody := serve(t, h.deps, http.MethodGet, "/audit", "")
	items := trailBody["items"].([]any)
	if code != http.StatusOK || len(items) != 3 || len(trail.items) != 3 {
		t.Fatalf("audit %d %v", code, trailBody)
	}
	first := items[0].(map[string]any)
	if first["unit"] != "u_root" || first["actor"] != "sub-1" || first["happenedAfter"].(map[string]any)["kind"] != "none" || len(first["pins"].([]any)) == 0 {
		t.Fatalf("entry %v", first)
	}
}

func TestMissingMemoAndModelAreNotFound(t *testing.T) {
	h, _ := newWorkbenchFixture(t)
	if code, _ := serve(t, h.deps, http.MethodGet, "/memos/nope", ""); code != http.StatusNotFound {
		t.Fatalf("missing memo %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/memos", `{"source":{"kind":"model","family":"shop_orders","id":"nope"}}`); code != http.StatusNotFound {
		t.Fatalf("missing model %d", code)
	}
}

func TestReportKeepsBlocksAndRecordsTheExport(t *testing.T) {
	h, trail := newWorkbenchFixture(t)
	_, m := serve(t, h.deps, http.MethodPost, "/memos", `{"source":{"kind":"model","family":"shop_orders","id":"repurchase"}}`)
	pinID := m["numbers"].([]any)[0].(map[string]any)["pin"].(string)
	body := `{"title":"Shop, December","blocks":[{"kind":"heading","text":"Shop"},{"kind":"number","pin":"` + pinID + `"},{"kind":"text","text":"We plan 2 more campaigns."},{"kind":"memo","memo":"shop-orders-repurchase"}]}`
	code, r := serve(t, h.deps, http.MethodPost, "/reports", body)
	blocks := r["blocks"].([]any)
	if code != http.StatusCreated || len(blocks) != 4 || blocks[2].(map[string]any)["typed"] != true || blocks[1].(map[string]any)["footer"] == nil {
		t.Fatalf("create %d %v", code, r)
	}
	id := r["id"].(string)
	code, again := serve(t, h.deps, http.MethodPut, "/reports/"+id, `{"title":"Shop, December","export":true,"blocks":[{"kind":"number","pin":"`+pinID+`"}]}`)
	if code != http.StatusOK || again["version"] != 2.0 || len(trail.items) != 1 {
		t.Fatalf("update %d %v %d", code, again, len(trail.items))
	}
	if code, list := serve(t, h.deps, http.MethodGet, "/reports", ""); code != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("list %d %v", code, list)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/reports/"+id, ""); code != http.StatusOK {
		t.Fatalf("get %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/reports", `{"title":"x","blocks":[{"kind":"number"}]}`); code != http.StatusBadRequest {
		t.Fatalf("bad block %d", code)
	}
	_ = h.deps.Docs.PutOnce(context.Background(), reportKey(id), "DELETED#2", []byte("{}"), fixedNow)
	for i, want := range []int{http.StatusNoContent, http.StatusNotFound} {
		rec := httptest.NewRecorder()
		newTestHandler(config.Config{Stage: "dev"}, h.deps).ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/reports/"+id, http.NoBody))
		if rec.Code != want {
			t.Fatalf("delete %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if len(trail.items) != 1 {
		t.Fatalf("a delete that another delete already marked writes no entry, got %d entries", len(trail.items))
	}
}

func TestModelsListEveryLearnedModelWithAVerdict(t *testing.T) {
	h, _ := newWorkbenchFixture(t)
	idx, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = idx
	code, body := serve(t, h.deps, http.MethodGet, "/models", "")
	items := body["items"].([]any)
	if code != http.StatusOK || len(items) != 1 {
		t.Fatalf("models %d %v", code, body)
	}
	row := items[0].(map[string]any)
	if row["health"].(map[string]any)["state"] != "not_monitored" || row["verdict"] == "" || row["atStake"].(map[string]any)["text"] == "" {
		t.Fatalf("row %v", row)
	}
}

func TestArchiveCopiesAuditEntriesOnly(t *testing.T) {
	archive := memArchive{}
	s := NewServer(config.Config{Stage: "dev"}, Deps{AuditArchive: archive})
	raw := json.RawMessage(`{"Records":[{"eventSource":"aws:dynamodb","eventName":"INSERT","dynamodb":{"NewImage":{"pk":{"S":"AUDIT#dev"},"sk":{"S":"T#2026-12-15T14:09:00.000000000Z#abc"},"body":{"S":"{}"}}}},` +
		`{"eventSource":"aws:dynamodb","eventName":"INSERT","dynamodb":{"NewImage":{"pk":{"S":"PIN#x"},"sk":{"S":"V#1"}}}}]}`)
	handled, err := s.ArchiveAudit(context.Background(), raw)
	if !handled || err != nil || len(archive) != 1 || archive["dev/2026-12-15T14:09:00.000000000Z-abc.json"] == nil {
		t.Fatalf("handled %v err %v archive %v", handled, err, archive)
	}
	if handled, _ := s.ArchiveAudit(context.Background(), json.RawMessage(`{"learnBrains":"x"}`)); handled {
		t.Fatal("a schedule event is not a stream event")
	}
}

func TestActionCountKeepsASQLPinOnlyWhenTheQueryGivesTheSameCount(t *testing.T) {
	h, pins := newPipelineFixture(t)
	h.deps.Readouts.Queries = pinQueries{homeQueries: h.queries, rows: [][]string{{"2965"}}}
	h.deps.Now = func() time.Time { return fixedNow }
	s := NewServer(config.Config{Stage: "dev"}, h.deps)
	f := home.Family{ID: "shop_orders"}
	w := s.pinWriter(f)
	kindOf := func(id string) string {
		p, err := w.Read(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return p.Kind
	}
	other, err := s.pinActionCount(context.Background(), w, f, "watch", `SELECT count(*) FROM "score_x" WHERE chance > 0.1`, 52)
	if err != nil || kindOf(other) != "job" {
		t.Fatalf("a different count keeps a job pin: %v", err)
	}
	same, err := s.pinActionCount(context.Background(), w, f, "watch", `SELECT count(*) FROM "score_x" WHERE chance > 0.1`, 2965)
	if err != nil || kindOf(same) != "sql" || len(pins.items) < 2 {
		t.Fatalf("the same count gives the sql pin: %v", err)
	}
}
