package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestScoreRecord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/programs/review-request/score" {
			_, _ = w.Write([]byte(`{"subject":"o1","score":0.3,"modelVersion":7,"shadow":true,"coldSubject":false}`))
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
	s, err := api.ScoreRecord(context.Background(), "review-request", gen.ScoreRequest{Subject: "o1"})
	if err != nil || s.ModelVersion != 7 || !s.Shadow {
		t.Fatalf("score %+v, err %v", s, err)
	}
	if _, err := api.ScoreRecord(context.Background(), "ghost", gen.ScoreRequest{Subject: "o1"}); err == nil {
		t.Fatal("want an error")
	}
}
