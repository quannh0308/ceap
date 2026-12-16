package fix

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type subjectAttempts map[string]store.FixAttempt

func (s subjectAttempts) LatestAttempt(_ context.Context, _, subject string) (store.FixAttempt, bool, error) {
	if subject == "broken" {
		return store.FixAttempt{}, false, errors.New("boom")
	}
	a, ok := s[subject]
	return a, ok, nil
}

func TestAttemptEstimatorMarksUsedUpGaps(t *testing.T) {
	two := 2
	attempts := subjectAttempts{
		"d1": {Attempt: 1, State: store.FixFailed},
		"d2": {Attempt: 2, State: store.FixFailed},
		"d3": {Attempt: 2, State: store.FixRunning},
	}
	gaps := []chooser.Gap{{GapID: "g0", Subject: "d0"}, {GapID: "g1", Subject: "d1"}, {GapID: "g2", Subject: "d2"}, {GapID: "g3", Subject: "d3"}}
	got, err := AttemptEstimator{Attempts: attempts}.EstimateGaps(context.Background(), chooser.RunRef{ProgramID: "data-fix"}, program.Action{Kind: Kind, MaxAttempts: &two}, gaps)
	if err != nil {
		t.Fatal(err)
	}
	for gap, applies := range map[string]bool{"g0": true, "g1": true, "g2": false, "g3": true} {
		if got[gap].Applies != applies {
			t.Fatalf("%s: %+v", gap, got[gap])
		}
	}
	if got["g2"].Note != NoteAttemptsUsed {
		t.Fatalf("note = %q", got["g2"].Note)
	}
	if _, err := (AttemptEstimator{Attempts: attempts}).EstimateGaps(context.Background(), chooser.RunRef{}, program.Action{}, []chooser.Gap{{Subject: "broken"}}); err == nil {
		t.Fatal("want an error")
	}
}

func TestChooserPicksFixUntilAttemptsAreUsed(t *testing.T) {
	two := 2
	spec := program.Spec{Actions: []program.Action{{Kind: Kind, Job: "j", MaxAttempts: &two}, {Kind: "route", Mode: "webhook"}}}
	attempts := subjectAttempts{"d2": {Attempt: 2, State: store.FixFailed}}
	est := map[string]chooser.Estimator{Kind: AttemptEstimator{Attempts: attempts}}
	gaps := []chooser.Gap{{GapID: "g1", Subject: "d1", Eligible: true}, {GapID: "g2", Subject: "d2", Eligible: true}}
	props, err := chooser.ProposeActions(context.Background(), chooser.RunRef{ProgramID: "data-fix"}, spec, gaps, est, chooser.Connected{})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, p := range props {
		kinds[p.GapID] = p.Choice.Chosen.Kind
	}
	if kinds["g1"] != Kind || kinds["g2"] == Kind {
		t.Fatalf("kinds = %v", kinds)
	}
}
