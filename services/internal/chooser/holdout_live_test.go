package chooser

import (
	"fmt"
	"math"
	"testing"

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
