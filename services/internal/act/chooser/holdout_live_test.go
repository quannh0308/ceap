package chooser

import (
	"fmt"
	"math"
	"testing"
	"time"

	"pgregory.net/rapid"
)

func TestAssignLiveArmKeepsTheHoldoutAndASubjectInOneArm(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		share := rapid.Float64Range(0.05, 0.3).Draw(t, "holdout")
		challenger := rapid.Float64Range(0, 0.5).Draw(t, "challenger")
		program := rapid.StringMatching(`[a-z]{3,8}`).Draw(t, "program")
		n, held := 20000, 0
		for i := range n {
			subject := fmt.Sprintf("s%d", i)
			arm := AssignLiveArm(program, subject, share, challenger)
			if arm != AssignLiveArm(program, subject, share, challenger) {
				t.Fatalf("subject %s changed arm", subject)
			}
			if (arm == ArmHoldout) != (AssignArm(program, subject, share) == ArmHoldout) {
				t.Fatalf("subject %s: the challenger arm moved the holdout", subject)
			}
			if arm == ArmHoldout {
				held++
			}
		}
		if got := float64(held) / float64(n); math.Abs(got-share) > 0.02 {
			t.Fatalf("holdout share %.3f, target %.3f", got, share)
		}
	})
}

func TestAssignLiveArmGivesTheChallengerItsShare(t *testing.T) {
	counts := map[Arm]int{}
	for i := range 10000 {
		counts[AssignLiveArm("catalog-fill", fmt.Sprintf("s%d", i), 0.1, 0.2)]++
	}
	got := float64(counts[ArmChallenger]) / float64(counts[ArmChallenger]+counts[ArmTreated])
	if math.Abs(got-0.2) > 0.02 {
		t.Fatalf("challenger share of treated %.3f, want 0.2", got)
	}
}

func TestSplitChallengerPutsEachTreatedGapInOneArm(t *testing.T) {
	var treated []Gap
	for i := range 2000 {
		treated = append(treated, Gap{GapID: fmt.Sprintf("g%d", i), Subject: fmt.Sprintf("s%d", i)})
	}
	treated, _ = SplitArms("p", 0.1, treated)
	champion, trial := SplitChallenger("p", 0.1, 0.2, treated)
	if len(champion)+len(trial) != len(treated) {
		t.Fatalf("lost gaps: %d + %d != %d", len(champion), len(trial), len(treated))
	}
	for _, g := range trial {
		if AssignLiveArm("p", g.Subject, 0.1, 0.2) != ArmChallenger {
			t.Fatalf("subject %s is not a challenger", g.Subject)
		}
	}
	if got := float64(len(trial)) / float64(len(treated)); math.Abs(got-0.2) > 0.04 {
		t.Fatalf("challenger share %.3f", got)
	}
}

func TestBuildActionRecordKeepsTheChallengerArm(t *testing.T) {
	props := MarkArm([]Proposal{{GapID: "g", Kind: KindNone}}, ArmChallenger)
	rec := BuildActionRecord(RunRef{RunID: "r", Mode: ModeLive}, props[0], time.Unix(0, 0))
	if rec.Arm == nil || *rec.Arm != string(ArmChallenger) {
		t.Fatalf("arm %v", rec.Arm)
	}
}
