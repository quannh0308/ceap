package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type fakeCheckStore struct {
	list []check.Check
	put  []check.Check
	err  error
}

func (f *fakeCheckStore) ListChecks(context.Context, string) ([]check.Check, error) {
	return f.list, f.err
}

func (f *fakeCheckStore) PutCheck(_ context.Context, _ string, c check.Check) error {
	f.put = append(f.put, c)
	return f.err
}

func checkDeps(store *fakeCheckStore, approver bool) Deps {
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.CheckStore = store
	deps.Findings = fakeFindings{list: retailFindings()}
	deps.Person = func(context.Context) string { return "ana" }
	deps.IsAppApprover = func(context.Context) bool { return approver }
	return deps
}

func proposedCheck() check.Check {
	matches := int64(12)
	return check.Check{ID: "proposed:abc", Kind: check.KindExpected, Column: "price", Rule: "price < 0", Explain: "Refunds.",
		Source: check.SourceProposed, Status: check.StatusProposed, Matches: &matches, Rows: 3000}
}

func TestListDatasetChecksGroupsBySourceAndStatus(t *testing.T) {
	accepted := proposedCheck()
	accepted.ID, accepted.Status = "proposed:def", check.StatusAccepted
	rejected := proposedCheck()
	rejected.ID, rejected.Status = "proposed:ghi", check.StatusRejected
	store := &fakeCheckStore{list: []check.Check{proposedCheck(), accepted, rejected}}
	code, body := serve(t, checkDeps(store, false), http.MethodGet, "/datasets/online_retail/checks", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	if len(body["builtIn"].([]any)) != len(check.BuiltInKinds) || len(body["proposed"].([]any)) != 1 || len(body["accepted"].([]any)) != 1 {
		t.Fatalf("body %v", body)
	}
	if first := body["proposed"].([]any)[0].(map[string]any); first["rule"] != "price < 0" || first["status"] != "proposed" || first["matches"] != 12.0 || first["rows"] != 3000.0 {
		t.Fatalf("first %v", first)
	}
	store.err = errors.New("boom")
	if code, _ := serve(t, checkDeps(store, false), http.MethodGet, "/datasets/online_retail/checks", ""); code != http.StatusInternalServerError {
		t.Fatalf("code %d", code)
	}
}

func TestReviewDatasetCheck(t *testing.T) {
	tests := []struct {
		name, body string
		approver   bool
		want       int
		status     string
	}{
		{"accept", `{"action":"accept"}`, true, http.StatusOK, "accepted"},
		{"reject", `{"action":"reject"}`, true, http.StatusOK, "rejected"},
		{"edit", `{"action":"edit","rule":"length(stock_code) = 6"}`, true, http.StatusOK, "accepted"},
		{"bad edit", `{"action":"edit","rule":"stock_code = (select 1)"}`, true, http.StatusBadRequest, ""},
		{"bad kind", `{"action":"edit","rule":"length(stock_code) = 6","kind":"learned"}`, true, http.StatusBadRequest, ""},
		{"not an approver", `{"action":"accept"}`, false, http.StatusForbidden, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeCheckStore{list: []check.Check{proposedCheck()}}
			code, body := serve(t, checkDeps(store, tt.approver), http.MethodPut, "/datasets/online_retail/checks/proposed:abc", tt.body)
			if code != tt.want || (tt.status != "" && body["status"] != tt.status) {
				t.Fatalf("%d %v", code, body)
			}
			if tt.status == "" && len(store.put) != 0 {
				t.Fatalf("stored %v", store.put)
			}
		})
	}
	edited := &fakeCheckStore{list: []check.Check{proposedCheck()}}
	_, body := serve(t, checkDeps(edited, true), http.MethodPut, "/datasets/online_retail/checks/proposed:abc", `{"action":"edit","rule":"length(stock_code) = 6","explain":"Codes have six characters."}`)
	if body["explain"] != "Codes have six characters." || body["matches"] != nil {
		t.Fatalf("edited %v", body)
	}
	rekinded := &fakeCheckStore{list: []check.Check{proposedCheck()}}
	_, body = serve(t, checkDeps(rekinded, true), http.MethodPut, "/datasets/online_retail/checks/proposed:abc", `{"action":"edit","rule":"length(stock_code) = 6","kind":"expected"}`)
	if body["kind"] != "expected" || body["status"] != "accepted" {
		t.Fatalf("kind not changed %v", body)
	}
	store := &fakeCheckStore{}
	if code, _ := serve(t, checkDeps(store, true), http.MethodPut, "/datasets/online_retail/checks/proposed:zzz", `{"action":"accept"}`); code != http.StatusNotFound {
		t.Fatalf("missing check: %d", code)
	}
}

func TestMarkFindingExpectedStoresAnAcceptedExpectedCheck(t *testing.T) {
	store := &fakeCheckStore{}
	code, body := serve(t, checkDeps(store, true), http.MethodPost, "/datasets/online_retail/findings/non_negative:price/expected", "")
	if code != http.StatusOK || body["status"] != "accepted" || body["covers"] != "non_negative:price" || len(store.put) != 1 {
		t.Fatalf("%d %v", code, body)
	}
	store.list = store.put
	code, body = serve(t, checkDeps(store, false), http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	for _, raw := range body["findings"].([]any) {
		f := raw.(map[string]any)
		if f["checkId"] == "non_negative:price" && f["fit"].(map[string]any)["kind"] != "expected" {
			t.Fatalf("fit %v", f["fit"])
		}
	}
	if code, _ := serve(t, checkDeps(store, true), http.MethodPost, "/datasets/online_retail/findings/nope/expected", ""); code != http.StatusNotFound {
		t.Fatalf("missing finding: %d", code)
	}
	if code, _ := serve(t, checkDeps(store, false), http.MethodPost, "/datasets/online_retail/findings/non_negative:price/expected", ""); code != http.StatusForbidden {
		t.Fatalf("not approver: %d", code)
	}
	deps := checkDeps(store, true)
	deps.CheckStore = nil
	if code, _ := serve(t, deps, http.MethodPost, "/datasets/online_retail/findings/non_negative:price/expected", ""); code != http.StatusInternalServerError {
		t.Fatalf("no store: %d", code)
	}
}
