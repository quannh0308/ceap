package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

func buildOrgNeedDeps(t *testing.T, person *string) (Deps, *fakeNeeds, fakeRequestFiles, *orgtest.Records) {
	t.Helper()
	deps, store, _, files := buildSenderDeps(t)
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	m.Give("root", org.RootUnit, org.Admin)
	m.Give("care_approver", "u_care", org.Approver)
	m.Give("fraud_admin", "u_fraud", org.Admin)
	m.Owners["dataset|online_retail"] = org.Owner{Kind: "dataset", ID: "online_retail", Unit: "u_care"}
	deps.Org = &org.Manager{Store: m, Records: r, Resolver: org.NewResolver(m, nil), Now: time.Now}
	deps.Person = func(context.Context) string { return *person }
	return deps, store, files, r
}

func TestDataRequestReachesTheUnitChannelAndTheInbox(t *testing.T) {
	who := "root"
	deps, store, files, r := buildOrgNeedDeps(t, &who)
	if code, body := serve(t, deps, http.MethodPut, "/org/units/u_retail/channel", `{"channel":"hand_off"}`); code != http.StatusOK || body["channel"] != "hand_off" {
		t.Fatalf("channel: %d %v", code, body)
	}
	code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	if code != http.StatusOK || body["request"].(map[string]any)["channel"] != "hand_off" || len(files) != 1 {
		t.Fatalf("request: %d %v", code, body)
	}
	who = "care_approver"
	code, body = serve(t, deps, http.MethodGet, "/org/inbox", "")
	reqs, _ := body["requests"].([]any)
	if code != http.StatusOK || len(reqs) != 1 || reqs[0].(map[string]any)["unitName"] != "Customer care" {
		t.Fatalf("inbox: %d %v", code, body)
	}
	who = "fraud_admin"
	if code, _ := serve(t, deps, http.MethodPost, "/org/inbox/online_retail/template:contact", `{"status":"accepted"}`); code != http.StatusNotFound {
		t.Fatalf("an admin of another unit: %d", code)
	}
	who = "care_approver"
	code, body = serve(t, deps, http.MethodPost, "/org/inbox/online_retail/template:contact", `{"status":"accepted"}`)
	if code != http.StatusOK || body["status"] != "accepted" || body["answeredBy"] != "care_approver" || body["unitName"] != "Customer care" {
		t.Fatalf("answer: %d %v", code, body)
	}
	if store.requests[0].Status != need.RequestAccepted || r.Inbox["online_retail"][0].Status != "accepted" {
		t.Fatalf("stored: %+v %+v", store.requests, r.Inbox)
	}
}

func TestSetDataOwnerTakesUnitAndSteward(t *testing.T) {
	who := "root"
	deps, _, _, r := buildOrgNeedDeps(t, &who)
	if code, _ := serve(t, deps, http.MethodPut, "/datasets/online_retail/owner", `{"channel":"copy"}`); code != http.StatusBadRequest {
		t.Fatalf("old body: %d", code)
	}
	code, body := serve(t, deps, http.MethodPut, "/datasets/online_retail/owner", `{"unit":"u_orders","steward":"root"}`)
	if code != http.StatusOK || body["unitName"] != "Orders and delivery" || body["steward"] != "root" || r.Owners["dataset|online_retail"].Unit != "u_orders" {
		t.Fatalf("owner: %d %v", code, body)
	}
	code, body = serve(t, deps, http.MethodPut, "/objects/dataset/online_retail/grants/u_fraud", `{"level":"use"}`)
	if code != http.StatusOK || body["level"] != "use" || body["unitName"] != "Fraud" {
		t.Fatalf("grant: %d %v", code, body)
	}
	if code, body := serve(t, deps, http.MethodPut, "/objects/dataset/online_retail/grants/u_fraud", `{"level":"build"}`); code != http.StatusBadRequest {
		t.Fatalf("build grant: %d %v", code, body)
	}
	code, body = serve(t, deps, http.MethodGet, "/org/units/u_fraud/received", "")
	if items, _ := body["items"].([]any); code != http.StatusOK || len(items) != 1 {
		t.Fatalf("received: %d %v", code, body)
	}
	code, body = serve(t, deps, http.MethodPut, "/org/units/u_retail/limits", `{"glueUsdMonth":5,"asksPerPerson30d":3}`)
	if code != http.StatusOK || body["asksPerPerson30d"] != float64(3) {
		t.Fatalf("limits: %d %v", code, body)
	}
	if code, _ := serve(t, deps, http.MethodPut, "/org/units/u_care/limits", `{"glueUsdMonth":6}`); code != http.StatusBadRequest {
		t.Fatalf("child above parent: %d", code)
	}
}

func TestALimitRefusalIsAConflictThatNamesTheUnit(t *testing.T) {
	err := fmt.Errorf("start ceap-dev-checks: %w", &org.LimitError{Kind: org.KindGlue, Unit: "u_payments", UnitName: "Payments", Limit: 0.5, Used: 0.44, Estimate: 0.44})
	code, body, ok := mapOrgError(err, gen.Error{})
	if !ok || code != http.StatusConflict || body.Code != "limit_reached" || !strings.Contains(body.Message, "Data jobs budget of Payments") || body.Details[0].(map[string]any)["estimate"] != 0.44 {
		t.Fatalf("%d %+v", code, body)
	}
}
