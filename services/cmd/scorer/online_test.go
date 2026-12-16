package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeOnline struct {
	row    map[string]float64
	live   bool
	put    []store.OnlineScore
	getErr error
}

func (f *fakeOnline) GetFeatureRow(context.Context, string, string) (map[string]float64, error) {
	return f.row, f.getErr
}

func (f *fakeOnline) PutOnlineScore(_ context.Context, o store.OnlineScore) error {
	f.put = append(f.put, o)
	return nil
}

func (f *fakeOnline) GetShadowState(context.Context, string) (bool, error) { return !f.live, nil }

func newOnlineScorer(t *testing.T, spec string, st *fakeOnline) *OnlineScorer {
	t.Helper()
	c, _ := newTestChecker(t)
	return &OnlineScorer{Programs: fakePrograms{spec: spec}, Registry: c.Champions.Registry, Champions: c.Champions, Store: st, Now: c.Now}
}

func reviewSpec(t *testing.T) string {
	return string(readFile(t, "../../../apps/review-request/template/program.yaml"))
}

func TestScoreRecordMatchesTheBatchVector(t *testing.T) {
	st := &fakeOnline{row: map[string]float64{"avg_amount": 181000, "avg_is_transfer": 1}}
	s := newOnlineScorer(t, reviewSpec(t), st)
	got, err := s.ScoreRecord(context.Background(), "review-request", gen.ScoreRequest{Subject: "o1"})
	if err != nil {
		t.Fatal(err)
	}
	e, _, _ := s.Champions.Read(context.Background(), "response-propensity")
	row, _ := registry.MergeFeatures(e.Features, st.row, nil)
	if got.Score != e.Predict(row) || !got.Shadow || got.ColdSubject || got.ModelVersion != 2 || len(st.put) != 1 {
		t.Fatalf("got %+v, stored %+v", got, st.put)
	}
}

func TestScoreRecordFlagsAColdSubjectAndLiveState(t *testing.T) {
	st := &fakeOnline{live: true}
	got, err := newOnlineScorer(t, reviewSpec(t), st).ScoreRecord(context.Background(), "review-request", gen.ScoreRequest{Subject: "o1"})
	if err != nil || !got.ColdSubject || got.Shadow {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestScoreRecordRefusesABatchProgram(t *testing.T) {
	spec := strings.Replace(reviewSpec(t), "serving: online", "serving: batch", 1)
	_, err := newOnlineScorer(t, spec, &fakeOnline{}).ScoreRecord(context.Background(), "review-request", gen.ScoreRequest{Subject: "o1"})
	var fe *dataset.FieldError
	if !errors.As(err, &fe) || fe.Field != "rank.serving" {
		t.Fatalf("err = %v", err)
	}
}

func TestScoreRecordErrors(t *testing.T) {
	s := newOnlineScorer(t, reviewSpec(t), &fakeOnline{getErr: errors.New("down")})
	if _, err := s.ScoreRecord(context.Background(), "p", gen.ScoreRequest{Subject: "o1"}); err == nil {
		t.Fatal("want feature row error")
	}
	s.Programs = fakePrograms{err: program.ErrProgramNotFound}
	if _, err := s.ScoreRecord(context.Background(), "p", gen.ScoreRequest{Subject: "o1"}); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	s.Programs = fakePrograms{spec: "program: ["}
	if _, err := s.ScoreRecord(context.Background(), "p", gen.ScoreRequest{Subject: "o1"}); err == nil {
		t.Fatal("want parse error")
	}
}

func TestChampionCacheDropForcesAReload(t *testing.T) {
	c, _ := newTestChecker(t)
	loader := c.Champions.Loader.(*fileLoader)
	_, _, _ = c.Champions.Read(context.Background(), "m")
	c.Champions.Drop("m")
	_, _, _ = c.Champions.Read(context.Background(), "m")
	if loader.opens != 2 {
		t.Fatalf("opens = %d", loader.opens)
	}
}
