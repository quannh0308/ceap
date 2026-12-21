package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

type scriptedModel struct {
	replies []string
	n       int
}

func (m *scriptedModel) Converse(context.Context, string, string) (text string, cost float64, err error) {
	if m.n >= len(m.replies) {
		return "{}", 0, nil
	}
	m.n++
	return m.replies[m.n-1], 0.0004, nil
}

// instantHeavy is a heavy query runner that writes its result blob at once, as the runner does when it ends.
type instantHeavy struct {
	blobs *memBlobs
	sqls  []string
}

func (h *instantHeavy) InvokeHeavy(ctx context.Context, payload []byte) error {
	var e struct {
		SQL, ResultPk, ResultSk, Kind string
	}
	_ = json.Unmarshal(payload, &e)
	h.sqls = append(h.sqls, e.SQL)
	rows := [][]string{{"delivered", "900", "900"}, {"canceled", "40", "40"}}
	if !strings.Contains(e.SQL, "GROUP BY") {
		rows = [][]string{{"940", "940"}}
	}
	if strings.Contains(e.SQL, "AS hidden") {
		rows = [][]string{{"2"}}
	}
	body, _ := json.Marshal(map[string]any{"rows": rows, "scannedBytes": 1 << 20})
	return h.blobs.PutBlob(ctx, e.ResultPk, e.ResultSk, body, fixedNow)
}

type memKB struct {
	written []askceap.Entry
	deleted []string
}

func (k *memKB) Retrieve(context.Context, string, []string, int) ([]askceap.Entry, error) {
	return nil, nil
}

func (k *memKB) Write(_ context.Context, es []askceap.Entry) error {
	k.written = append(k.written, es...)
	return nil
}

func (k *memKB) Delete(_ context.Context, ids []string) error {
	k.deleted = append(k.deleted, ids...)
	return nil
}

func TestAFreeAskOnABaseTableRunsThroughTheHeavyRunnerAndFinishesOnRead(t *testing.T) {
	h := newHomeFixture()
	plan := `{"kind":"plan","plan":{"table":"ds_shop_orders","measures":[{"name":"orders","measure":"count"}],"groups":["order_status"],"order":[{"column":"orders","desc":true}],"limit":10}}`
	heavy := &instantHeavy{blobs: h.blobs}
	kb := &memKB{}
	h.deps.FreeAsk = FreeAskDeps{Model: &scriptedModel{replies: []string{plan, "Most orders are delivered: {orders_delivered}."}}, Heavy: heavy, Knowledge: kb, Athena: athenarun.Runner{}}
	code, body := serve(t, h.deps, http.MethodPost, "/families/shop_orders/asks", `{"text":"How many orders per status?"}`)
	if code != http.StatusOK || body["state"] != askceap.StateRunning {
		t.Fatalf("code %d body %v", code, body)
	}
	if !strings.Contains(heavy.sqls[0], `HAVING COUNT(*) >= 20`) || !strings.Contains(heavy.sqls[0], "c._dataset_version = 1") {
		t.Fatalf("sql %s", heavy.sqls[0])
	}
	code, got := serve(t, h.deps, http.MethodGet, "/families/shop_orders/asks/"+body["askId"].(string), "")
	if code != http.StatusOK || got["state"] != askceap.StateAnswered || got["text"] != "Most orders are delivered: 900 orders." || got["hiddenGroups"] != 2.0 {
		t.Fatalf("code %d answer %v", code, got)
	}
	if got["strength"] != askceap.StrengthObserved || !strings.HasPrefix(got["readAs"].(string), "the count of orders") || len(kb.written) != 1 {
		t.Fatalf("answer %v entries %d", got, len(kb.written))
	}
	code, again := serve(t, h.deps, http.MethodPost, "/families/shop_orders/asks", `{"plan":`+planOf(got)+`}`)
	if code != http.StatusOK || again["reusedFrom"] == nil || len(heavy.sqls) != 3 {
		t.Fatalf("Run again with the same plan must reuse: %d %v %d", code, again, len(heavy.sqls))
	}
}

func planOf(answer map[string]any) string {
	b, _ := json.Marshal(answer["plan"])
	return string(b)
}

func TestAFreeAskNeedsTextAPlanOrAReading(t *testing.T) {
	h := newHomeFixture()
	h.deps.FreeAsk = FreeAskDeps{Model: &scriptedModel{}}
	if code, _ := serve(t, h.deps, http.MethodPost, "/families/shop_orders/asks", `{"text":"  "}`); code != http.StatusBadRequest {
		t.Fatalf("code %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/families/shop_orders/asks", `{"reading":1}`); code != http.StatusBadRequest {
		t.Fatalf("a reading with no ask id: %d", code)
	}
	h.deps.FreeAsk = FreeAskDeps{}
	if code, _ := serve(t, h.deps, http.MethodPost, "/families/shop_orders/asks", `{"text":"x"}`); code != http.StatusServiceUnavailable {
		t.Fatalf("no model: %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/families/shop_orders/asks/nope", ""); code != http.StatusNotFound {
		t.Fatalf("unknown ask: %d", code)
	}
}

func TestTheRefreshWritesStoredUnderstandingOnceAndDeletesOldEntries(t *testing.T) {
	h := newHomeFixture()
	kb := &memKB{}
	h.deps.FreeAsk = FreeAskDeps{Knowledge: kb}
	srv := NewServer(config.Config{Stage: "dev"}, h.deps)
	if err := srv.RefreshUnderstanding(context.Background(), "shop_orders"); err != nil || len(kb.written) == 0 {
		t.Fatalf("%v %d", err, len(kb.written))
	}
	first := len(kb.written)
	if err := srv.RefreshUnderstanding(context.Background(), "shop_orders"); err != nil || len(kb.written) != first {
		t.Fatalf("an unchanged refresh wrote again: %v %d", err, len(kb.written))
	}
	if h.queries.sqls != nil {
		t.Fatalf("the refresh ran a query: %v", h.queries.sqls)
	}
	idx, _, _ := srv.readKBIndex(context.Background(), "shop_orders")
	idx.Hash, idx.IDs = "old", append(idx.IDs, "gone#1")
	_ = srv.writeKBIndex(context.Background(), "shop_orders", idx)
	if err := srv.RefreshUnderstanding(context.Background(), "shop_orders"); err != nil || len(kb.deleted) != 1 || kb.deleted[0] != "gone#1" {
		t.Fatalf("%v deleted %v", err, kb.deleted)
	}
	if err := srv.DeleteUnderstanding(context.Background(), "shop_orders"); err != nil || len(kb.deleted) != 1+first {
		t.Fatalf("delete %v %d", err, len(kb.deleted))
	}
	for _, e := range kb.written {
		if strings.Contains(e.Text, "@") {
			t.Fatalf("entry %q", e.Text)
		}
	}
}
