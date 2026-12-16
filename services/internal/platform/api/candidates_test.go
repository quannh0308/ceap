package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type fakeBoard struct {
	board candidate.Board
	err   error
}

func (f fakeBoard) ReadBoard(context.Context, string) (candidate.Board, error) { return f.board, f.err }

func catalogBoard() candidate.Board {
	champ := candidate.Candidate{Program: "catalog-fill", Kind: candidate.KindFillMethod, ID: "auto_fill:lookup_same_key", Status: candidate.StatusChampion,
		Reason: "first fill method", EvalSet: "catalog-fill/2026-12-13/description",
		Scorecard: candidate.Scorecard{Metric: candidate.MetricExactMatch, Value: 0.85, CI95: [2]float64{0.78, 0.92}, Rows: 100}}
	chal := candidate.Candidate{Program: "catalog-fill", Kind: candidate.KindFillMethod, ID: "enrich:app:rag-enrich/grounded", Status: candidate.StatusOfflineFailed,
		Reason: "does not beat", EvalSet: "catalog-fill/2026-12-13/description", LiveArm: "none",
		Scorecard: candidate.Scorecard{Metric: candidate.MetricExactMatch, Rows: 20, CostPerAction: 0.00003}}
	return candidate.Board{
		Candidates: []candidate.Candidate{champ, chal},
		Champions:  map[string]string{candidate.KindFillMethod: champ.ID},
		Sets:       []candidate.EvalSet{{ID: champ.EvalSet, Rows: 100, Truth: "masked values", FrozenAt: "t"}},
	}
}

func serveCandidates(t *testing.T, path string, reader CandidateReader, programs *memPrograms) (status int, body map[string]any) {
	t.Helper()
	deps := Deps{Programs: programs, Candidates: reader}
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{}, deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return rec.Code, body
}

func TestCandidateRoutes(t *testing.T) {
	programs := &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1}}}
	reader := fakeBoard{board: catalogBoard()}
	status, body := serveCandidates(t, "/programs/catalog-fill/candidates", reader, programs)
	if status != http.StatusOK || len(body["candidates"].([]any)) != 2 || len(body["sets"].([]any)) != 1 {
		t.Fatalf("list %d %v", status, body)
	}
	status, body = serveCandidates(t, "/programs/catalog-fill/candidate?candidate=enrich:app:rag-enrich/grounded", reader, programs)
	text, _ := body["explanation"].(string)
	if status != http.StatusOK || body["champion"] == nil || !strings.Contains(text, "not good enough offline") || !strings.Contains(text, "85.0%") {
		t.Fatalf("explain %d %v", status, body)
	}
	status, body = serveCandidates(t, "/programs/catalog-fill/candidate?candidate=auto_fill:lookup_same_key", reader, programs)
	if text, _ := body["explanation"].(string); status != http.StatusOK || !strings.Contains(text, "It is the champion") {
		t.Fatalf("explain champion %d %v", status, body)
	}
	if status, body = serveCandidates(t, "/programs/catalog-fill/candidate?candidate=nope", reader, programs); status != http.StatusNotFound || body["code"] != "candidate_not_found" {
		t.Fatalf("missing %d %v", status, body)
	}
	if status, _ = serveCandidates(t, "/programs/other/candidates", reader, &memPrograms{}); status != http.StatusNotFound {
		t.Fatalf("no program %d", status)
	}
	if status, _ = serveCandidates(t, "/programs/catalog-fill/candidates", fakeBoard{err: errors.New("boom")}, programs); status != http.StatusInternalServerError {
		t.Fatalf("error %d", status)
	}
	if status, body = serveCandidates(t, "/programs/catalog-fill/candidates", nil, programs); status != http.StatusOK || len(body["candidates"].([]any)) != 0 {
		t.Fatalf("no registry %d %v", status, body)
	}
}

func TestStatusWordsFallsBackToTheStatus(t *testing.T) {
	if statusWords("odd") != "odd" || statusWords(candidate.StatusLive) != "in a live check" {
		t.Fatal("status words")
	}
}

func TestCandidateListCarriesDrift(t *testing.T) {
	programs := &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1}}}
	board := catalogBoard()
	board.Drift = &candidate.Drift{Week: "2026-12-14", Limit: 0.2, Features: []candidate.FeatureDrift{{Feature: "freight", PSI: 0.31, Drifted: true}}}
	_, body := serveCandidates(t, "/programs/catalog-fill/candidates", fakeBoard{board: board}, programs)
	drift, _ := body["drift"].(map[string]any)
	features, _ := drift["features"].([]any)
	if drift["week"] != "2026-12-14" || len(features) != 1 || features[0].(map[string]any)["drifted"] != true {
		t.Fatalf("drift %v", body["drift"])
	}
	_, body = serveCandidates(t, "/programs/catalog-fill/candidates", fakeBoard{board: catalogBoard()}, programs)
	if _, ok := body["drift"]; ok {
		t.Fatalf("drift before any check %v", body["drift"])
	}
}
