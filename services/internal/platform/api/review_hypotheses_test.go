package api

import (
	"strings"
	"testing"
)

func TestReviewHypothesesTakesBackAContradictionAndKeepsEveryOtherField(t *testing.T) {
	verdicts := []map[string]any{
		{"hypothesis_id": "h1", "claim": "Late rows grow faster than early rows", "kind": "compare", "verdict": "held", "effect": 0.05, "min_effect": 0.05, "novel": true,
			"text": "Late rows grow faster than early rows. Late rows went from 1,561,700 for 2015-01 to 1,551,669 for 2015-06 (-0.6%), against -5.7% for early rows.", "model_id": "m"},
		{"hypothesis_id": "h2", "claim": "Rows fell", "kind": "trend", "verdict": "held", "effect": -0.2, "min_effect": 0.05, "novel": true,
			"text": "Rows fell. Rows went from 1,000 for 2015 to 800 for 2016 (-20.0%).", "model_id": "m"},
	}
	out := ReviewHypotheses(verdicts)
	if out[0]["verdict"] != "cannot_check" || out[0]["novel"] != false || !strings.Contains(out[0]["reason"].(string), "should rise") || out[0]["model_id"] != "m" {
		t.Fatalf("h1 %v", out[0])
	}
	if out[1]["verdict"] != "held" || out[1]["novel"] != true {
		t.Fatalf("h2 agrees with its numbers: %v", out[1])
	}
}
