package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type fakeScorer struct {
	got gen.ScoreRequest
	err error
}

func (f *fakeScorer) ScoreRecord(_ context.Context, _ string, r gen.ScoreRequest) (gen.OnlineScore, error) {
	f.got = r
	return gen.OnlineScore{Subject: r.Subject, Score: 0.3, ModelVersion: 7, Shadow: true}, f.err
}

func TestPostProgramScore(t *testing.T) {
	scorer := &fakeScorer{}
	path := "/programs/review-request/score"
	code, body := serve(t, Deps{Scorer: scorer}, http.MethodPost, path, `{"subject":"o1","record":{"delay_days":3}}`)
	if code != http.StatusOK || body["shadow"] != true || (*scorer.got.Record)["delay_days"] != 3 {
		t.Fatalf("status %d body %v", code, body)
	}
	if code, _ := serve(t, Deps{}, http.MethodPost, path, `{"subject":"o1"}`); code != http.StatusNotFound {
		t.Fatalf("without a scorer status = %d", code)
	}
	if code, _ := serve(t, Deps{Scorer: scorer}, http.MethodPost, path, `{"subject":""}`); code != http.StatusBadRequest {
		t.Fatalf("empty subject status = %d", code)
	}
	scorer.err = errors.New("boom")
	if code, _ := serve(t, Deps{Scorer: scorer}, http.MethodPost, path, `{"subject":"o1"}`); code != http.StatusInternalServerError {
		t.Fatalf("failing scorer status = %d", code)
	}
}
