package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/candidate"
	"github.com/quannh0308/ceap/services/internal/chooser"
	"github.com/quannh0308/ceap/services/internal/program"
)

type fakeCandidates struct {
	put []candidate.Candidate
	err error
}

func (f *fakeCandidates) ReadBoard(context.Context, string) (candidate.Board, error) {
	return candidate.Board{Champions: map[string]string{}}, f.err
}

func (f *fakeCandidates) PutCandidate(_ context.Context, c candidate.Candidate) error {
	f.put = append(f.put, c)
	return nil
}

func (f *fakeCandidates) FreezeSet(context.Context, string, candidate.EvalSet) (bool, error) {
	return true, nil
}

func (f *fakeCandidates) SetChampion(context.Context, string, string, string, string) error {
	return nil
}

func TestRecordCandidatesScoresTheMaskedChecksOfARun(t *testing.T) {
	store := &fakeCandidates{}
	deps := chooseDeps{candidates: store, now: func() time.Time { return time.Unix(0, 0) }}
	spec := program.Spec{Program: "catalog-fill", Actions: []program.Action{{Kind: "auto_fill", Method: "lookup_same_key"}}}
	p := chooser.Preview{Autofill: &chooser.AutofillSummary{Masked: []chooser.MaskedCheck{{Field: "description", Masked: 60, Filled: 50, Correct: 45}}}}
	run := chooser.RunRef{RunID: "r1", RunDay: "2026-12-13"}
	if err := recordCandidates(context.Background(), deps, run, spec, p); err != nil {
		t.Fatal(err)
	}
	if len(store.put) != 1 || store.put[0].Status != candidate.StatusChampion || store.put[0].Scorecard.Value != 0.75 {
		t.Fatalf("put %+v", store.put)
	}
	store.err = errors.New("boom")
	if err := recordCandidates(context.Background(), deps, run, spec, p); err == nil {
		t.Fatal("want error")
	}
	if err := recordCandidates(context.Background(), chooseDeps{}, run, spec, p); err != nil {
		t.Fatal(err)
	}
}
