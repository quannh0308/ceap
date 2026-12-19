package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func TestAPeakFeePolicyIsKeptWithWhoSetItAndReadBack(t *testing.T) {
	h := newHomeFixture()
	h.deps.Person = func(context.Context) string { return "owner" }
	if code, _ := serve(t, h.deps, http.MethodGet, "/families/shop_orders/policies/peak-fee", ""); code != http.StatusNotFound {
		t.Fatalf("no policy yet: %d", code)
	}
	body := `{"zones":["161","237"],"hours":[17,18,19],"amount":2.5,"currency":"USD","from":"2016-12-01","to":"2016-12-31"}`
	if code, got := serve(t, h.deps, http.MethodPut, "/families/shop_orders/policies/peak-fee", body); code != http.StatusOK || got["amount"] != 2.5 || got["to"] != "2016-12-31" {
		t.Fatalf("put %d %v", code, got)
	}
	code, got := serve(t, h.deps, http.MethodGet, "/families/shop_orders/policies/peak-fee", "")
	if code != http.StatusOK || got["currency"] != "USD" || got["from"] != "2016-12-01" || len(got["hours"].([]any)) != 3 {
		t.Fatalf("get %d %v", code, got)
	}
	var kept cube.PeakFee
	if err := json.Unmarshal(h.blobs.items["POLICY#shop_orders/"+store.PeakFeeSK], &kept); err != nil || kept.SetBy != "owner" || kept.SetAt == "" {
		t.Fatalf("kept %+v %v", kept, err)
	}
}

func TestAPeakFeePolicyCEAPCannotReadIsRefused(t *testing.T) {
	h := newHomeFixture()
	for _, body := range []string{
		`{"zones":["161"],"hours":[18],"amount":2,"currency":"usd"}`,
		`{"zones":["not a zone"],"hours":[18],"amount":2,"currency":"USD"}`,
		`{"zones":["161"],"hours":[18],"amount":2,"currency":"USD","from":"2016-12-31","to":"2016-12-01"}`,
		`{"zones":[],"hours":[18],"amount":2,"currency":"USD"}`,
	} {
		if code, got := serve(t, h.deps, http.MethodPut, "/families/shop_orders/policies/peak-fee", body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %v", body, code, got)
		}
	}
	if len(h.blobs.items) != 0 {
		t.Fatalf("a refused policy was kept: %v", h.blobs.items)
	}
}
