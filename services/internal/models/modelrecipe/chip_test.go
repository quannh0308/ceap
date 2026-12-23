package modelrecipe_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

func TestTheChipReadsTheBlocksOwnVerdictAndAnUnknownOneReadsRan(t *testing.T) {
	raw, err := os.ReadFile("testdata/chips.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct{ State, Verdict, Chip string }
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if got := mr.Chip(r.State, r.Verdict); got != r.Chip {
			t.Errorf("Chip(%q, %q) = %q, want %q", r.State, r.Verdict, got, r.Chip)
		}
	}
}

func TestTheVerdictComesFromTheBlocksOwnOutput(t *testing.T) {
	for want, data := range map[string]map[string]any{
		mr.VerdictLost: {"verdict": "lost"}, mr.VerdictFailed: {"passed": false, "verdict": nil}, mr.VerdictPassed: {"passed": true}, "": {"decision": "kept"},
	} {
		if got := mr.VerdictOf(data); got != want {
			t.Errorf("VerdictOf(%v) = %q, want %q", data, got, want)
		}
	}
}

func TestEveryStepWhoseLineSaysItFailedOrLostReadsSoOnItsChip(t *testing.T) {
	run := mr.Run{Blocks: map[string]mr.BlockState{
		mr.BlockMeasure: {State: mr.RunPassed, Sentence: "The picks were 10.7% slower. This is worse than the baseline.", Verdict: mr.VerdictLost},
		mr.BlockJudge:   {State: mr.RunPassed, Sentence: "Its calibration error is 0.200 and must be at most 0.05: failed.", Verdict: mr.VerdictFailed},
		mr.BlockAccept:  {State: mr.RunPassed, Sentence: "The check failed, so there is still no champion: the recipe uses its rule or baseline."},
	}}
	if hits := strings.Join(mr.CheckRun(run), "\n"); strings.Contains(hits, "chip reads") {
		t.Errorf("a chip read from the verdict still says the opposite of its line:\n%s", hits)
	}
}

func TestPRAUCReadsAsFindingTheRareOutcomeNeverAsPairs(t *testing.T) {
	for _, line := range []string{"PR-AUC 0.13 vs rule 0.05", "PR-AUC gap +0.020, AUC 0.71", "Live model: PR-AUC 0.13."} {
		got := plain.Text(line)
		if strings.Contains(got, "PR-it") || strings.Contains(got, "PR-AUC") || strings.Contains(got, "PR-") {
			t.Errorf("Text(%q) = %q", line, got)
		}
		if strings.Contains(line, "PR-AUC 0.13") && strings.Contains(got, "13 of 100 pairs") {
			t.Errorf("a PR-AUC read as pairs: %q", got)
		}
	}
}
