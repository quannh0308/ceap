package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestCheckPayment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/programs/fraud-check/check" {
			_, _ = w.Write([]byte(`{"decision":"hold","score":0.94,"modelVersion":2,"actionId":"A-1","reason":"score_above_threshold"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"not_found","message":"x","details":[]}`))
	}))
	t.Cleanup(srv.Close)
	api, err := NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	d, err := api.CheckPayment(context.Background(), "fraud-check", gen.Payment{TransactionId: "T-1"})
	if err != nil || d.Decision != "hold" || *d.ActionId != "A-1" {
		t.Fatalf("decision %+v, err %v", d, err)
	}
	if _, err := api.CheckPayment(context.Background(), "ghost", gen.Payment{}); err == nil {
		t.Fatal("want an error")
	}
}
