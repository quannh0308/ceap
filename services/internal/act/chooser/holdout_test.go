package chooser

import (
	"fmt"
	"math"
	"testing"

	"pgregory.net/rapid"
)

func TestAssignArmAtEdgeShares(t *testing.T) {
	cases := []struct {
		name  string
		share float64
	}{
		{"min share", 0.01},
		{"max share", 0.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			held := 0
			for i := range 100_000 {
				if AssignArm("catalog-fill", fmt.Sprintf("s-%d", i), tc.share) == ArmHoldout {
					held++
				}
			}
			if got := float64(held) / 100_000; math.Abs(got-tc.share) > 0.01 {
				t.Fatalf("share %v, want %v", got, tc.share)
			}
		})
	}
}

func TestAssignArmIsKeyedByProgram(t *testing.T) {
	differs := false
	for i := range 200 {
		s := fmt.Sprintf("s-%d", i)
		differs = differs || AssignArm("a", s, 0.5) != AssignArm("b", s, 0.5)
	}
	if !differs {
		t.Fatal("programs share the same split")
	}
}

func TestSplitArmsKeepsEveryGapOnce(t *testing.T) {
	gaps := make([]Gap, 1000)
	for i := range gaps {
		gaps[i] = Gap{GapID: fmt.Sprintf("g-%d", i), Subject: fmt.Sprintf("s-%d", i)}
	}
	treated, holdout := SplitArms("review-request", 0.1, gaps)
	if len(treated)+len(holdout) != len(gaps) || len(holdout) == 0 {
		t.Fatalf("treated %d holdout %d", len(treated), len(holdout))
	}
	for _, g := range holdout {
		if AssignArm("review-request", g.Subject, 0.1) != ArmHoldout {
			t.Fatalf("gap %s in the wrong arm", g.GapID)
		}
	}
}

func TestHoldoutShareStaysWithinOnePointOfTarget(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		programID := rapid.StringMatching(`[a-z][a-z0-9-]{2,20}`).Draw(t, "program")
		share := rapid.Float64Range(0.01, 0.5).Draw(t, "share")
		n := rapid.IntRange(100_000, 110_000).Draw(t, "subjects")
		prefix := rapid.StringMatching(`[a-z0-9]{1,6}`).Draw(t, "prefix")
		held := 0
		for i := range n {
			if AssignArm(programID, fmt.Sprintf("%s-%d", prefix, i), share) == ArmHoldout {
				held++
			}
		}
		if got := float64(held) / float64(n); math.Abs(got-share) > 0.01 {
			t.Fatalf("holdout share %v, target %v", got, share)
		}
	})
}

func TestArmIsStableAcrossRuns(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		programID := rapid.StringMatching(`[a-z][a-z0-9-]{2,20}`).Draw(t, "program")
		subject := rapid.String().Draw(t, "subject")
		share := rapid.Float64Range(0.01, 0.5).Draw(t, "share")
		first := AssignArm(programID, subject, share)
		for range 3 {
			if AssignArm(programID, subject, share) != first {
				t.Fatal("arm changed")
			}
		}
	})
}

func TestFraudHoldoutOfPaymentKeysStaysWithinOnePointOfFivePercent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		step := rapid.IntRange(1, 744).Draw(t, "step")
		cents := rapid.Int64Range(1, 1_000_000_000).Draw(t, "cents")
		held := 0
		const n = 100_000
		for i := range n {
			if AssignArm("fraud-check", fmt.Sprintf("%d-C%d-%d", step, i, cents), 0.05) == ArmHoldout {
				held++
			}
		}
		if got := float64(held) / n; math.Abs(got-0.05) > 0.01 {
			t.Fatalf("holdout share %v", got)
		}
	})
}

func TestAGapThatNamesItsPairArmKeepsIt(t *testing.T) {
	gaps := []Gap{{GapID: "a", Subject: "161", Field: FieldPairTreated}, {GapID: "b", Subject: "237", Field: FieldPairHeld}}
	for _, share := range []float64{0.01, 0.5} {
		treated, holdout := SplitArms("guidance-nyc", share, gaps)
		if len(treated) != 1 || treated[0].Subject != "161" || len(holdout) != 1 || holdout[0].Subject != "237" {
			t.Fatalf("share %.2f: treated %+v holdout %+v", share, treated, holdout)
		}
	}
}
