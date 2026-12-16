package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
)

type fakeCandidates struct {
	put   []candidate.Candidate
	board *candidate.Board
	err   error
}

func (f *fakeCandidates) ReadBoard(context.Context, string) (candidate.Board, error) {
	if f.board != nil {
		return *f.board, f.err
	}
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

func challengerBoard() *candidate.Board {
	return &candidate.Board{
		Champions: map[string]string{candidate.KindFillMethod: "auto_fill:lookup_same_key"},
		Candidates: []candidate.Candidate{
			{Program: "catalog-fill", Kind: candidate.KindFillMethod, ID: "auto_fill:lookup_same_key", Status: candidate.StatusChampion},
			{Program: "catalog-fill", Kind: candidate.KindFillMethod, ID: "ask:", Status: candidate.StatusOfflinePassed},
		},
	}
}

func countArms(props []chooser.Proposal) map[chooser.Arm]int {
	n := map[chooser.Arm]int{}
	for i := range props {
		n[props[i].Arm]++
	}
	return n
}

func TestLiveRunRoutesAShareOfTreatedGapsToTheChallenger(t *testing.T) {
	deps, db, writer, _ := buildDeps(t, 400)
	db.run["mode"] = stringValue("live")
	runLiveChoose(t, deps)
	before := countArms(writer.props)
	deps, db, writer, _ = buildDeps(t, 400)
	db.run["mode"] = stringValue("live")
	deps.candidates = &fakeCandidates{board: challengerBoard()}
	runLiveChoose(t, deps)
	var props []chooser.Proposal
	for _, ps := range deps.files.(*fakeFiles).written {
		props = append(props, ps...)
	}
	props = append(props, writer.props...)
	after := countArms(props)
	if after[chooser.ArmHoldout] != before[chooser.ArmHoldout] || after[chooser.ArmChallenger] == 0 {
		t.Fatalf("before %v after %v", before, after)
	}
	for i := range props {
		p := &props[i]
		if p.Arm == chooser.ArmChallenger && p.Kind == "auto_fill" {
			t.Fatalf("challenger gap %s used the champion's method", p.GapID)
		}
		if p.Arm != chooser.ArmChallenger && p.Kind == "ask" {
			t.Fatalf("champion gap %s used the challenger's method", p.GapID)
		}
	}
}

func TestReadLivePairFailsWhenTheBoardCannotBeRead(t *testing.T) {
	if _, err := readLivePair(context.Background(), &fakeCandidates{err: errors.New("boom")}, "p"); err == nil {
		t.Fatal("want error")
	}
}
