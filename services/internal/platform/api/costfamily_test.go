package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestARequestOnAFamilyRouteNamesItsFamilyForTheLedger(t *testing.T) {
	var got []string
	h := withCostFamily(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = append(got, store.FamilyOf(r.Context())) }))
	for _, p := range []string{"/families/nyc_yellow/written-brief", "/datasets/card_history/asked", "/programs/p1", "/families"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, p, http.NoBody))
	}
	if len(got) != 4 || got[0] != "nyc_yellow" || got[1] != "card_history" || got[2] != "" || got[3] != "" {
		t.Fatalf("families %q", got)
	}
}

func TestAnEventNamesTheFamilyItWorksFor(t *testing.T) {
	cases := map[string]string{
		`{"refreshHome":"nyc_yellow"}`:                        "nyc_yellow",
		`{"understandingRefresh":"card_history"}`:             "card_history",
		`{"analyst":{"family":"telco","dataset":"telco_x"}}`:  "telco",
		`{"detail":{"dataset":"hdfs_1b","family":"hdfs_1b"}}`: "hdfs_1b",
		`{"understandAll":"hourly"}`:                          "",
		`not json`:                                            "",
	}
	for raw, want := range cases {
		if got := eventFamily(json.RawMessage(raw)); got != want {
			t.Errorf("%s: %q, want %q", raw, got, want)
		}
	}
}
