package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

type fakeNeeds struct {
	needs    []need.Need
	requests []need.Request
	err      error
}

func (f *fakeNeeds) ListNeeds(context.Context, string) ([]need.Need, []need.Request, error) {
	return f.needs, f.requests, f.err
}

func (f *fakeNeeds) PutNeed(_ context.Context, _ string, n need.Need) error {
	f.needs = append(f.needs, n)
	return f.err
}

func (f *fakeNeeds) PutRequest(_ context.Context, _ string, r need.Request) error {
	f.requests = slices.DeleteFunc(f.requests, func(old need.Request) bool { return old.NeedID == r.NeedID })
	f.requests = append(f.requests, r)
	return f.err
}

func buildNeedDeps(t *testing.T) (Deps, *fakeNeeds) {
	t.Helper()
	deps, _ := buildAppDeps(t, "sub-mia")
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	deps.Apps = catalog
	d := proposedRetail()
	d.RowCount = 3000
	plain := schemaDeps(d, "sub-1")
	cols := retailColumns()
	cols[2].NullCount = 700
	deps.Datasets, deps.Actor = plain.Datasets, plain.Actor
	deps.Profiles = fakeProfiles{columns: cols}
	store := &fakeNeeds{needs: []need.Need{{ID: "proposed:gift_wrap", Source: need.SourceProposed, What: "gift wrap",
		Why: "to plan packing", Status: need.StatusProposed, Suggested: &need.Suggestion{Column: "gift_wrap", Type: "string"}}}}
	deps.Needs = store
	return deps, store
}

func TestListDataNeedsRanksMeasuredFirst(t *testing.T) {
	deps, _ := buildNeedDeps(t)
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/needs", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	needs := body["needs"].([]any)
	first := needs[0].(map[string]any)
	if first["needId"] != "measured:customer_id" || first["effect"].(map[string]any)["measured"] != true {
		t.Fatalf("first need %v", first)
	}
	ids := map[string]bool{}
	for _, n := range needs {
		ids[n.(map[string]any)["needId"].(string)] = true
	}
	for _, want := range []string{"template:contact", "proposed:gift_wrap"} {
		if !ids[want] {
			t.Errorf("missing %s in %v", want, ids)
		}
	}
	if first["requestText"] == nil {
		t.Error("no request text")
	}
}

func TestReviewAndRequestDataNeed(t *testing.T) {
	deps, store := buildNeedDeps(t)
	code, body := serve(t, deps, http.MethodPut, "/datasets/online_retail/needs/proposed:gift_wrap", `{"action":"accept"}`)
	if code != http.StatusOK || body["status"] != "open" {
		t.Fatalf("%d %v", code, body)
	}
	code, body = serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	if code != http.StatusOK || body["request"].(map[string]any)["status"] != "open" || len(store.requests) != 1 {
		t.Fatalf("%d %v", code, body)
	}
	code, _ = serve(t, deps, http.MethodPut, "/datasets/online_retail/needs/template:contact", `{"action":"accept"}`)
	if code != http.StatusBadRequest {
		t.Errorf("review of a template need: %d", code)
	}
	code, _ = serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/nope/request", `{}`)
	if code != http.StatusNotFound {
		t.Errorf("unknown need: %d", code)
	}
}

func TestDataNeedWritesNeedAnApprover(t *testing.T) {
	deps, _ := buildNeedDeps(t)
	deps.IsAppApprover = func(context.Context) bool { return false }
	code, _ := serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	if code != http.StatusForbidden {
		t.Errorf("code %d", code)
	}
	deps.IsAppApprover = func(context.Context) bool { return true }
	deps.Needs = nil
	code, _ = serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	if code < 500 {
		t.Errorf("no store: %d", code)
	}
	deps.Profiles = fakeProfiles{err: dataset.ErrQueryFailed}
	code, _ = serve(t, deps, http.MethodGet, "/datasets/online_retail/needs", "")
	if code < 500 {
		t.Errorf("profile error: %d", code)
	}
}

func TestInsightsStoryNamesTheTopNeed(t *testing.T) {
	deps, _ := buildNeedDeps(t)
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	needs := body["story"].(map[string]any)["needs"].([]any)
	last := needs[len(needs)-1].(string)
	if !strings.HasPrefix(last, "Data to ask for first: customer_id is empty on 700 rows") {
		t.Errorf("story needs %v", needs)
	}
}

func TestDataThatNamesNoPersonGetsNoContactAsk(t *testing.T) {
	deps, _ := buildNeedDeps(t)
	d := proposedRetail()
	d.RowCount, d.Schema.PIIColumns = 3000, nil
	deps.Datasets = &fakeDatasets{latest: d}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/needs", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	for _, n := range body["needs"].([]any) {
		if n.(map[string]any)["needId"] == "template:contact" {
			t.Fatalf("a contact ask on data with no person: %v", body["needs"])
		}
	}
}

func TestProposalsForPersonalDataOrANameTheDataKeepsByIDAreLeftOut(t *testing.T) {
	proposed := func(what, column string) need.Need {
		return need.Need{ID: "proposed:" + column, Source: need.SourceProposed, What: what, Status: need.StatusProposed, Suggested: &need.Suggestion{Column: column}}
	}
	needs := []need.Need{proposed("Passenger's name", "passenger_name"), proposed("Driver ID", "driver_id"), proposed("Pickup location name", "pickup_location_name"),
		proposed("Customer feedback", "customer_feedback"), proposed("Delivery date", "delivery_date"), {ID: need.SourceTemplate + ":contact", Source: need.SourceTemplate}}
	got := dropUnfitProposals(needs, []need.Column{{Name: "PULocationID"}, {Name: "fare_amount"}})
	var ids []string
	for _, n := range got {
		ids = append(ids, n.ID)
	}
	if !slices.Equal(ids, []string{"proposed:customer_feedback", "proposed:delivery_date", "template:contact"}) {
		t.Fatalf("kept %v", ids)
	}
}

// IBM churn and online retail, walk 7: every proposal there is answered by the data's shape.
func TestProposalsTheDataAnswersOrCannotTakeAreLeftOut(t *testing.T) {
	proposed := func(what, column string) need.Need {
		return need.Need{ID: "proposed:" + column, Source: need.SourceProposed, What: what, Status: need.StatusProposed, Suggested: &need.Suggestion{Column: column}}
	}
	ibm := []need.Need{proposed("customer feedback", "customer_feedback"), proposed("customer lifetime value", "customer_lifetime_value"),
		proposed("customer service usage", "service_usage"), proposed("customer subscription start date", "subscription_start_date"),
		proposed("customer subscription end date", "subscription_end_date"), proposed("referral source", "referral_source")}
	got := dropProposalsTheDataAnswers(ibm, []need.Column{{Name: "tenure"}, {Name: "phone_service"}, {Name: "internet_service"}, {Name: "total_charges"}})
	if len(got) != 1 || got[0].ID != "proposed:referral_source" {
		t.Fatalf("ibm kept %+v", got)
	}
	retail := []need.Need{{ID: "template:delivered_at", Source: need.SourceTemplate, What: "No delivery date", Suggested: &need.Suggestion{Column: "delivered_at"}},
		proposed("delivery date", "delivery_date"), proposed("product category", "product_category")}
	got = dropProposalsTheDataAnswers(retail, []need.Column{{Name: "stock_code"}, {Name: "description"}, {Name: "invoice_date"}})
	if len(got) != 1 || got[0].ID != "template:delivered_at" {
		t.Fatalf("retail kept %+v", got)
	}
}
