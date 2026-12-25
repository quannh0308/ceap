package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type shopCatalog struct {
	sets     map[string]dataset.Dataset
	profiles map[string][]dataset.ColumnProfile
}

func (c shopCatalog) ListDatasetVersions(_ context.Context, id string) ([]dataset.Dataset, error) {
	if d, ok := c.sets[id]; ok {
		return []dataset.Dataset{d}, nil
	}
	return nil, nil
}

func (c shopCatalog) ReadProfile(_ context.Context, id string, _ int) ([]dataset.ColumnProfile, error) {
	return c.profiles[id], nil
}

func (c shopCatalog) GetLatestDataset(_ context.Context, id string) (dataset.Dataset, error) {
	if d, ok := c.sets[id]; ok {
		return d, nil
	}
	return dataset.Dataset{}, dataset.ErrNotFound
}

func (c shopCatalog) GetDatasetVersion(ctx context.Context, id string, _ int) (dataset.Dataset, error) {
	return c.GetLatestDataset(ctx, id)
}

func (shopCatalog) PutDatasetVersion(context.Context, dataset.Dataset) error { return nil }

func (shopCatalog) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

func pcol(name, typ string, distinct, rows, nulls int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: distinct, RowCount: rows, NullCount: nulls, NonNullCount: rows - nulls}
}

func pdate(name string, rows, nulls int64) dataset.ColumnProfile {
	c := pcol(name, "timestamp", rows, rows, nulls)
	c.Min, c.Max = ptrTo("2016-09-04 21:15:19"), ptrTo("2018-10-17 17:30:18")
	return c
}

func ptrTo[T any](v T) *T { return &v }

func newShopCatalog() shopCatalog {
	status := pcol("order_status", "string", 8, 1000, 0)
	status.TopValues = []dataset.TopValue{{Value: "delivered", Count: 970}}
	score := pcol("review_score", "bigint", 5, 990, 0)
	score.Mean, score.Min, score.Max = ptrTo(4.1), ptrTo("1"), ptrTo("5")
	price := pcol("price", "double", 500, 1100, 0)
	price.Mean = ptrTo(120.0)
	photos := pcol("product_photos_qty", "bigint", 9, 300, 6)
	photos.Mean = ptrTo(2.0)
	region := pcol("customer_state", "string", 27, 1000, 0)
	region.TopValues = []dataset.TopValue{{Value: "SP", Count: 420}}
	ds := func(id string, rows int64, key []string, at string) dataset.Dataset {
		return dataset.Dataset{ID: id, Version: 1, Status: dataset.StatusReady, RowCount: rows,
			Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: key, TimeColumn: at}}
	}
	return shopCatalog{
		sets: map[string]dataset.Dataset{
			"shop_orders":  ds("shop_orders", 1000, []string{"order_id"}, "order_purchase_timestamp"),
			"shop_items":   ds("shop_items", 1100, []string{"order_id", "order_item_id"}, ""),
			"shop_reviews": ds("shop_reviews", 990, []string{"review_id", "order_id"}, ""), "shop_customers": ds("shop_customers", 1000, []string{"customer_id"}, ""),
			"shop_products": ds("shop_products", 300, []string{"product_id"}, ""),
		},
		profiles: map[string][]dataset.ColumnProfile{
			"shop_orders": {pcol("order_id", "string", 1000, 1000, 0), pcol("customer_id", "string", 1000, 1000, 0), status,
				pdate("order_purchase_timestamp", 1000, 0), pdate("order_delivered_customer_date", 1000, 30)},
			"shop_items":     {pcol("order_id", "string", 990, 1100, 0), pcol("order_item_id", "bigint", 3, 1100, 0), pcol("product_id", "string", 300, 1100, 0), price},
			"shop_reviews":   {pcol("review_id", "string", 990, 990, 0), pcol("order_id", "string", 985, 990, 0), score},
			"shop_customers": {pcol("customer_id", "string", 1000, 1000, 0), pcol("customer_unique_id", "string", 960, 1000, 0), region},
			"shop_products":  {pcol("product_id", "string", 300, 300, 0), pcol("product_category_name", "string", 40, 300, 6), photos},
		},
	}
}

type keyedPrograms struct{ byID map[string]program.Version }

func (k *keyedPrograms) PutProgramVersion(_ context.Context, v program.Version) error {
	k.byID[v.ID] = v
	return nil
}

func (k *keyedPrograms) GetLatestProgram(_ context.Context, id string) (program.Version, error) {
	if v, ok := k.byID[id]; ok {
		return v, nil
	}
	return program.Version{}, program.ErrProgramNotFound
}

func (k *keyedPrograms) GetProgramVersion(ctx context.Context, id string, _ int) (program.Version, error) {
	return k.GetLatestProgram(ctx, id)
}

type memBlobs struct {
	mu    sync.Mutex
	items map[string][]byte
}

func (m *memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[pk+"/"+sk] = body
	return nil
}

func (m *memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.items[pk+"/"+sk]
	return b, ok, nil
}

type recordingJobs struct {
	jobs  []string
	plans []home.Plan
}

func (r *recordingJobs) StartJob(_ context.Context, job string, p home.Plan) error {
	r.jobs, r.plans = append(r.jobs, job), append(r.plans, p)
	return nil
}

type homeQueries struct {
	sqls []string
	err  error
}

func (c *homeQueries) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	c.sqls = append(c.sqls, sql)
	if c.err != nil {
		return nil, c.err
	}
	if strings.HasPrefix(sql, "WITH o AS") {
		return []readout.Row{{"_all", "960", "30", "90", "270", "4", "0"}, {"at risk", "100", "0", "0", "0", "0", "0"}}, nil
	}
	return []readout.Row{{"p1", "bed", "5", "4", "3", "120.5", "0", "", "2", "1", "0.5", "no_review,few_photos", "1"}}, nil
}

type homeFixture struct {
	deps     Deps
	blobs    *memBlobs
	jobs     *recordingJobs
	queries  *homeQueries
	programs *keyedPrograms
}

func newHomeFixture() homeFixture {
	cat := newShopCatalog()
	h := homeFixture{blobs: &memBlobs{items: map[string][]byte{}}, jobs: &recordingJobs{}, queries: &homeQueries{}, programs: &keyedPrograms{byID: map[string]program.Version{}}}
	stored := business.Stored{Dataset: "shop_orders", Result: business.Result{Reads: []business.Read{{Dataset: "shop_items", Version: 1}, {Dataset: "shop_reviews", Version: 1},
		{Dataset: "shop_customers", Version: 1}, {Dataset: "shop_products", Version: 1}},
		Questions: []business.Fact{{Kind: "target", Finding: "Twelve items have no review.", Support: 9, SQL: "WITH target"}}, LinkFormat: business.LinkFormat}}
	h.deps = Deps{DatasetVersions: cat, Profiles: cat, Datasets: cat, Programs: h.programs, Readouts: ReadoutDeps{Queries: h.queries},
		Questions: &memQuestions{items: map[string]business.Stored{"shop_orders": stored}},
		Findings:  fakeFindingList{}, Home: HomeDeps{Blobs: h.blobs, Jobs: h.jobs, RollupJob: "ceap-dev-rollup", StatusJob: "ceap-dev-status"},
		Actor: func(context.Context) string { return "user-sub" }, Now: func() time.Time { return fixedNow }}
	return h
}

type fakeFindingList struct{}

func (fakeFindingList) ListFindings(_ context.Context, id string, _ int) ([]check.Finding, error) {
	if id == "shop_reviews" {
		return []check.Finding{{CheckID: "unique_key", Kind: "unique_key", Failing: 5, Share: 0.005}}, nil
	}
	return nil, nil
}

func (h homeFixture) storeRollup(t *testing.T) {
	t.Helper()
	body, _ := json.Marshal(home.Rollup{Status: home.StateReady, Table: "rollup_shop_orders_product", Rows: 300, BuiltAt: "2026-12-14T10:00:00Z",
		Versions: map[string]int{"shop_orders": 1, "shop_items": 1, "shop_reviews": 1, "shop_customers": 1, "shop_products": 1},
		Filters:  map[string]int64{"no_review": 12, "few_photos": 150}, NoReviewPeople: 9, NoReviewProducts: 11, FewPhotoPeople: 400, Buyers: 900,
		EmptyRecords: map[string]int64{"shop_orders": 31}})
	h.blobs.items["ROLLUP#shop_orders/PRODUCT"] = body
}

func TestGetDataHomeBuildsTheSummaryAndStartsTheRollup(t *testing.T) {
	h := newHomeFixture()
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/home", "")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	if body["sentence"] != "An online store: 4,390 rows in 5 tables, Sep 2016 to Oct 2018. Most are order lines (1,100)." || len(h.jobs.jobs) != 1 || h.jobs.jobs[0] != "ceap-dev-rollup" {
		t.Fatalf("body %v jobs %v", body["sentence"], h.jobs.jobs)
	}
	family := body["family"].(map[string]any)
	if family["name"] != "Shop" || len(family["tables"].([]any)) != 5 || len(body["actions"].([]any)) != 3 {
		t.Fatalf("family %v actions %v", family, body["actions"])
	}
	h.storeRollup(t)
	_, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/home", "")
	first := body["actions"].([]any)[0].(map[string]any)
	if first["id"] != home.ActionContact || first["title"] != "Add a contact column so CEAP can ask customers" || len(h.jobs.jobs) != 1 {
		t.Fatalf("first action %v jobs %v", first, h.jobs.jobs)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/datasets/missing_set/home", ""); code != http.StatusNotFound {
		t.Fatalf("missing family status %d", code)
	}
}

func TestListDatasetProductsReadsAPageOfTheRollup(t *testing.T) {
	h := newHomeFixture()
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/products", "")
	if code != http.StatusOK || body["state"] != "building" || len(body["rows"].([]any)) != 0 {
		t.Fatalf("status %d body %v", code, body)
	}
	h.storeRollup(t)
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/products?filter=no_review&sort=no_review&q=bed&limit=10", "")
	if code != http.StatusOK || body["state"] != "ready" || body["total"] != 1.0 || body["limit"] != 10.0 {
		t.Fatalf("status %d body %v", code, body)
	}
	row := body["rows"].([]any)[0].(map[string]any)
	if row["product"] != "p1" || row["next"].(map[string]any)["actionId"] != home.ActionReviews || len(body["filters"].([]any)) != 5 {
		t.Fatalf("row %v filters %v", row, body["filters"])
	}
	if !strings.Contains(h.queries.sqls[len(h.queries.sqls)-1], `"rollup_shop_orders_product") WHERE contains(flags, 'no_review')`) {
		t.Fatalf("sql %s", h.queries.sqls)
	}
	for _, bad := range []string{"sort=x", "filter=x", "limit=500", "offset=-1"} {
		if code, _ := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/products?"+bad, ""); code != http.StatusBadRequest {
			t.Fatalf("%s status %d", bad, code)
		}
	}
	h.queries.err = errors.New("athena down")
	if code, _ := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/products", ""); code != http.StatusBadGateway {
		t.Fatalf("query error status %d", code)
	}
}

func TestListDatasetProductsExplainsAFamilyWithoutItems(t *testing.T) {
	h := newHomeFixture()
	cat := h.deps.Profiles.(shopCatalog)
	cat.profiles["shop_items"] = cat.profiles["shop_items"][:2]
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/products", "")
	if code != http.StatusOK || body["state"] != "unavailable" || body["reason"] == nil {
		t.Fatalf("status %d body %v", code, body)
	}
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/customers", "")
	if code != http.StatusOK || body["state"] != "unavailable" {
		t.Fatalf("customers status %d body %v", code, body)
	}
}

func TestGetDatasetCustomersMeasuresOnceAndStores(t *testing.T) {
	h := newHomeFixture()
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/customers", "")
	if code != http.StatusOK || body["people"] != 960.0 || body["repeat"] != 30.0 || body["maxOrders"] != 4.0 {
		t.Fatalf("status %d body %v", code, body)
	}
	region := body["topRegion"].(map[string]any)
	if region["label"] != "SP" || region["share"] != 0.42 {
		t.Fatalf("region %v", region)
	}
	segments := body["segments"].([]any)
	atRisk := segments[3].(map[string]any)
	if len(segments) != 5 || atRisk["segment"] != "at_risk" || atRisk["people"] != 100.0 || atRisk["actionId"] != "segment-at_risk" {
		t.Fatalf("segments %v", segments)
	}
	serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/customers", "")
	if len(h.queries.sqls) != 1 {
		t.Fatalf("queries %d, want the stored answer", len(h.queries.sqls))
	}
	h.queries.err = errors.New("down")
	delete(h.blobs.items, "CUSTOMERS#shop_orders/LATEST")
	if code, _ := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/customers", ""); code != http.StatusBadGateway {
		t.Fatalf("status %d", code)
	}
}

func TestListDatasetActionsRanksWithState(t *testing.T) {
	h := newHomeFixture()
	h.storeRollup(t)
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/actions", "")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	byID := map[string]map[string]any{}
	for _, a := range body["actions"].([]any) {
		m := a.(map[string]any)
		byID[m["id"].(string)] = m
	}
	reviews := byID[home.ActionReviews]
	if reviews["state"] != "blocked" || reviews["blocked"] != home.NoContact || reviews["count"] != 9.0 || reviews["why"] != "9 people own 11 products with no review." {
		t.Fatalf("reviews %v", reviews)
	}
	if byID["request-shop_orders"]["by"] != "source" || byID["request-shop_orders"]["count"] != 31.0 || byID["status-columns"]["state"] != "suggested" {
		t.Fatalf("actions %v", byID)
	}
	written, _ := json.Marshal(home.StatusResult{Table: "status_shop_orders", Rows: 1000, LastWritten: "2026-12-14T23:11:04Z"})
	h.blobs.items["STATUS#shop_orders/RESULT"] = written
	_, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/actions", "")
	for _, a := range body["actions"].([]any) {
		if m := a.(map[string]any); m["id"] == home.ActionStatus && (m["state"] != "running" || m["since"] != "2026-12-14T23:11:04Z") {
			t.Fatalf("written status columns are on: %v", m)
		}
	}
}

func TestStartDatasetActionCreatesOneScheduledCampaign(t *testing.T) {
	h := newHomeFixture()
	h.storeRollup(t)
	schedules := &fakeProgramSchedules{}
	h.deps.Schedules = schedules
	code, body := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/campaign-reviews/start", `{"cadence":"weekly","products":["p1"]}`)
	if code != http.StatusOK || body["state"] != "running" || body["programId"] != "campaign-reviews-shop-orders" || body["cadence"] != "weekly" {
		t.Fatalf("status %d body %v", code, body)
	}
	v := h.programs.byID["campaign-reviews-shop-orders"]
	if !strings.Contains(v.SpecYAML, "schedule: weekly(MON) 09:00") || !strings.Contains(v.GapsSQL, "IN ('p1')") || len(schedules.synced) != 1 {
		t.Fatalf("program %+v synced %d", v, len(schedules.synced))
	}
	code, body = serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/campaign-reviews/start", `{}`)
	if code != http.StatusOK || body["state"] != "running" || len(schedules.synced) != 1 {
		t.Fatalf("second start status %d body %v", code, body)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/nope/start", `{}`); code != http.StatusNotFound {
		t.Fatalf("unknown action status %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/campaign-photos/start", `{"products":["bad id"]}`); code != http.StatusBadRequest {
		t.Fatalf("bad product status %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/campaign-photos/start", `{"cadence":"hourly"}`); code != http.StatusConflict {
		t.Fatalf("bad cadence status %d", code)
	}
}

func TestStartDatasetActionOpensADataRequest(t *testing.T) {
	h := newHomeFixture()
	needs := &fakeNeeds{}
	h.deps.Needs, h.deps.Person, h.deps.IsAppApprover = needs, func(context.Context) string { return "sub-mia" }, func(context.Context) bool { return true }
	h.deps.Audit = &fakeAudit{}
	code, body := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/request-shop_orders/start", `{}`)
	if code != http.StatusOK || body["state"] != "running" || len(needs.requests) != 1 || needs.requests[0].NeedID != "measured:order_delivered_customer_date" {
		t.Fatalf("status %d body %v requests %+v", code, body, needs.requests)
	}
	_, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/actions", "")
	for _, a := range body["actions"].([]any) {
		if m := a.(map[string]any); m["id"] == "request-shop_orders" && m["state"] != "running" {
			t.Fatalf("request state %v", m)
		}
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/request-shop_orders/start", `{}`); code != http.StatusOK || len(needs.requests) != 1 {
		t.Fatalf("a second start sends again: %d", code)
	}
	other := newHomeFixture()
	other.deps.Needs, other.deps.Person, other.deps.IsAppApprover = &fakeNeeds{}, func(context.Context) string { return "sub-mia" }, func(context.Context) bool { return false }
	if code, _ := serve(t, other.deps, http.MethodPost, "/datasets/shop_orders/actions/request-shop_orders/start", `{}`); code != http.StatusForbidden {
		t.Fatalf("a person outside approvers: %d", code)
	}
}

func TestStatusColumnsTurnOnAndRead(t *testing.T) {
	h := newHomeFixture()
	h.storeRollup(t)
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/status", "")
	if code != http.StatusOK || body["enabled"] != false || body["entity"] != "order_id" || len(body["columns"].([]any)) != 9 {
		t.Fatalf("status %d body %v", code, body)
	}
	h.blobs.items["BRAIN#shop_orders/LATEST"] = []byte(`{"status":"ready","models":[{"name":"low-score-risk","state":"champion","version":2,` +
		`"examples":1,"positives":1,"scores":{"table":"score_shop_orders_low_score_risk","topCut":0.3,"open":5,"watch":1}}]}`)
	code, body = serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/status", `{"enabled":true}`)
	if code != http.StatusOK || body["enabled"] != true || len(h.jobs.jobs) != 1 || h.jobs.jobs[0] != "ceap-dev-status" {
		t.Fatalf("status %d body %v jobs %v", code, body, h.jobs.jobs)
	}
	plan := h.jobs.plans[0]
	if plan.Table != "status_shop_orders" || plan.Orders == nil || len(plan.Flags) == 0 || plan.Risk == nil || plan.Risk.Version != 2 {
		t.Fatalf("plan %+v", plan)
	}
	h.blobs.items["STATUS#shop_orders/RESULT"] = []byte(`{"table":"status_shop_orders","rows":1000,"counts":[{"nextAction":"none","rows":1000}],` +
		`"sample":[{"record_key":"o1"}],"lastWritten":"2026-12-14T10:00:00Z","risk":{"scored":900,"high":90,"topCut":0.3}}`)
	_, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/status", "")
	if body["risk"].(map[string]any)["high"] != 90.0 || body["rows"] != 1000.0 || body["table"] != "status_shop_orders" || len(body["sample"].([]any)) != 1 || body["lastWritten"] == nil {
		t.Fatalf("body %v", body)
	}
	code, _ = serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/status-columns/start", `{}`)
	if code != http.StatusOK || len(h.jobs.jobs) != 1 {
		t.Fatalf("start status %d jobs %v", code, h.jobs.jobs)
	}
	if code, _ := serve(t, h.deps, http.MethodPut, "/datasets/shop_orders/status", `{"enabled":false}`); code != http.StatusOK || len(h.jobs.jobs) != 1 {
		t.Fatalf("turn off status %d", code)
	}
}

func TestRefreshHomeRunsTheStatusJobWhenOn(t *testing.T) {
	h := newHomeFixture()
	h.storeRollup(t)
	s := NewServer(config.Config{}, h.deps)
	ctx := context.Background()
	if err := s.RefreshHome(ctx, "shop_orders", ""); err != nil || len(h.jobs.jobs) != 0 {
		t.Fatalf("off: err %v jobs %v", err, h.jobs.jobs)
	}
	_ = home.WriteSetting(ctx, h.blobs, "shop_orders", home.Setting{Enabled: true})
	h.programs.byID["campaign-reviews-shop-orders"] = program.Version{ID: "campaign-reviews-shop-orders", DatasetID: "shop_orders"}
	if err := s.RefreshHome(ctx, "", "campaign-reviews-shop-orders"); err != nil || len(h.jobs.jobs) != 1 || h.jobs.plans[0].Programs[0] != "campaign-reviews-shop-orders" {
		t.Fatalf("on: err %v jobs %v", err, h.jobs.plans)
	}
	if err := s.RefreshHome(ctx, "", "no-such-program"); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshHome(ctx, "missing_set", ""); err != nil {
		t.Fatal(err)
	}
}

func TestDataHomeWithoutStoresStillAnswers(t *testing.T) {
	h := newHomeFixture()
	h.deps.Home = HomeDeps{}
	s := NewServer(config.Config{}, h.deps)
	if _, err := s.GetDataHome(context.Background(), gen.GetDataHomeRequestObject{Id: "shop_orders"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDatasetStatusColumns(context.Background(), gen.SetDatasetStatusColumnsRequestObject{Id: "shop_orders",
		Body: &gen.SetDatasetStatusColumnsJSONRequestBody{Enabled: true}}); !errors.Is(err, ErrHomeStoreMissing) {
		t.Fatalf("err %v", err)
	}
	if _, err := s.SetDatasetStatusColumns(context.Background(), gen.SetDatasetStatusColumnsRequestObject{Id: "shop_orders"}); err == nil {
		t.Fatal("a missing body is refused")
	}
	if _, err := s.GetDataHome(context.Background(), gen.GetDataHomeRequestObject{Id: "Bad Id"}); err == nil {
		t.Fatal("a bad id is refused")
	}
}

func TestStartDatasetActionTurnsStatusOnAndLeavesSegmentsToTheWizard(t *testing.T) {
	h := newHomeFixture()
	h.storeRollup(t)
	body, _ := json.Marshal(home.Customers{People: 960, Segments: []home.Segment{{Name: "at_risk", People: 100}},
		Versions: map[string]int{"shop_orders": 1, "shop_items": 1, "shop_reviews": 1, "shop_customers": 1, "shop_products": 1}})
	h.blobs.items["CUSTOMERS#shop_orders/LATEST"] = body
	code, out := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/status-columns/start", `{}`)
	if code != http.StatusOK || out["state"] != "running" || len(h.jobs.jobs) != 1 {
		t.Fatalf("status %d body %v jobs %v", code, out, h.jobs.jobs)
	}
	code, out = serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/actions/segment-at_risk/start", `{}`)
	if code != http.StatusOK || out["kind"] != "program" || !strings.Contains(out["link"].(string), "template=customer-value") {
		t.Fatalf("segment status %d body %v", code, out)
	}
}

func TestEveryTableOfAFamilyOpensTheMainTablesHome(t *testing.T) {
	h := newHomeFixture()
	var tables []dataset.Dataset
	for _, id := range []string{"shop_orders", "shop_items", "shop_reviews", "shop_customers", "shop_products"} {
		tables = append(tables, dataset.Dataset{ID: id, Version: 1, Status: dataset.StatusReady})
	}
	h.deps.Catalog = &fakeCatalog{datasets: tables}
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_items/home", "")
	if code != http.StatusOK || body["id"] != "shop_orders" || len(body["family"].(map[string]any)["tables"].([]any)) != 5 {
		t.Fatalf("status %d id %v", code, body["id"])
	}
	numbers := body["numbers"].(map[string]any)
	if numbers["rows"] != 4390.0 || len(numbers["tables"].([]any)) != 5 || body["timing"] == nil {
		t.Fatalf("numbers %v timing %v", numbers, body["timing"])
	}
}

func TestAReadingNeedsAProposalBeforeAnAnswer(t *testing.T) {
	h := newHomeFixture()
	code, _ := serve(t, h.deps, http.MethodPut, "/families/shop_orders/readings", `{"dataset":"shop_orders","column":"nope","meaning":"none"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("status %d", code)
	}
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/home", "")
	if code != http.StatusOK || body["readings"] == nil {
		t.Fatalf("status %d readings %v", code, body["readings"])
	}
}

func TestAPersonCorrectsARowNounAndTheHomeCountsWithIt(t *testing.T) {
	h := newHomeFixture()
	if code, _ := serve(t, h.deps, http.MethodPut, "/families/shop_orders/nouns", `{"dataset":"elsewhere","noun":"thing"}`); code != http.StatusBadRequest {
		t.Fatalf("a table outside the family: status %d", code)
	}
	if code, _ := serve(t, h.deps, http.MethodPut, "/families/shop_orders/nouns", `{"dataset":"shop_items","noun":"x1"}`); code != http.StatusBadRequest {
		t.Fatalf("a noun with digits: status %d", code)
	}
	code, body := serve(t, h.deps, http.MethodPut, "/families/shop_orders/nouns", `{"dataset":"shop_items","noun":"Basket  Line"}`)
	if code != http.StatusOK || body["nouns"].(map[string]any)["shop_items"] != "basket line" {
		t.Fatalf("status %d body %v", code, body)
	}
	_, page := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/home", "")
	if !strings.Contains(fmt.Sprint(page["contains"]), "shop_items, basket lines") {
		t.Fatalf("contains %v", page["contains"])
	}
}
