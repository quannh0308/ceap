package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type liveStore struct {
	board candidate.Board
	put   []candidate.Candidate
	err   error
}

func (l *liveStore) ReadBoard(context.Context, string) (candidate.Board, error) {
	return l.board, l.err
}
func (l *liveStore) PutCandidate(_ context.Context, c candidate.Candidate) error {
	l.put = append(l.put, c)
	return nil
}
func (l *liveStore) FreezeSet(context.Context, string, candidate.EvalSet) (bool, error) {
	return true, nil
}
func (l *liveStore) SetChampion(context.Context, string, string, string, string) error { return nil }

func liveReadout(withChallenger bool) readout.Readout {
	arms := map[string]readout.ArmStats{"treated": {Outcomes: 500, Successes: 100}, "holdout": {Outcomes: 500, Successes: 50}}
	if withChallenger {
		arms["challenger"] = readout.ArmStats{Outcomes: 500, Successes: 110}
	}
	return readout.Readout{Arms: arms}
}

func TestApplyLiveCheck(t *testing.T) {
	board := candidate.Board{
		Champions: map[string]string{candidate.KindFillMethod: "a"},
		Candidates: []candidate.Candidate{
			{Program: "p", Kind: candidate.KindFillMethod, ID: "a", Status: candidate.StatusChampion},
			{Program: "p", Kind: candidate.KindFillMethod, ID: "b", Status: candidate.StatusOfflinePassed},
		},
	}
	st := &liveStore{board: board}
	s := NewServer(config.Config{}, Deps{Candidates: st, Now: func() time.Time { return time.Unix(0, 0) }})
	got, err := s.applyLiveCheck(context.Background(), "p", liveReadout(true))
	if err != nil || got == nil || got.Decision != "retired" || got.Challenger != "b" || len(st.put) != 1 {
		t.Fatalf("got %+v err %v put %+v", got, err, st.put)
	}
	if out := convertReadout(liveReadout(true)); out.Arms.Challenger == nil || out.Arms.Challenger.Successes != 110 {
		t.Fatalf("arms %+v", out.Arms)
	}
	if got, err := s.applyLiveCheck(context.Background(), "p", liveReadout(false)); got != nil || err != nil {
		t.Fatalf("no challenger arm: %+v %v", got, err)
	}
	st.err = errors.New("boom")
	if _, err := s.applyLiveCheck(context.Background(), "p", liveReadout(true)); err == nil {
		t.Fatal("want error")
	}
}
