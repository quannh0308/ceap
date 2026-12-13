package candidate

import (
	"testing"

	"pgregory.net/rapid"
)

func TestScoreCountsCountsUnfilledRowsAsWrong(t *testing.T) {
	card := ScoreCounts(MetricExactMatch, "seed", 30, 40, 50, 0.001)
	if card.Value != 0.6 || card.Coverage != 0.8 || card.Failed != 10 || card.Rows != 50 {
		t.Fatalf("card %+v", card)
	}
	if card.CI95[0] >= 0.6 || card.CI95[1] <= 0.6 || card.CI95[0] < 0.4 || card.CI95[1] > 0.8 {
		t.Fatalf("interval %v", card.CI95)
	}
	if card.CostPerAction != 0.001 || card.P95Ms != nil {
		t.Fatalf("cost %v p95 %v", card.CostPerAction, card.P95Ms)
	}
}

func TestScoreOutcomesReadsTheP95Latency(t *testing.T) {
	rows := make([]Outcome, 100)
	for i := range rows {
		rows[i] = Outcome{Correct: i%2 == 0, Ms: float64(i + 1)}
	}
	card := ScoreOutcomes(MetricExactMatch, "s", rows)
	if card.P95Ms == nil || *card.P95Ms != 95 {
		t.Fatalf("p95 %v", card.P95Ms)
	}
	if empty := ScoreOutcomes(MetricExactMatch, "s", nil); empty.Rows != 0 || empty.CI95 != [2]float64{} {
		t.Fatalf("empty %+v", empty)
	}
}

func TestScoreCountsIsTheSameOnARerunOfAFrozenSet(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		total := rapid.IntRange(1, 300).Draw(t, "total")
		filled := rapid.IntRange(0, total).Draw(t, "filled")
		correct := rapid.IntRange(0, filled).Draw(t, "correct")
		seed := rapid.String().Draw(t, "seed")
		a := ScoreCounts(MetricExactMatch, seed, correct, filled, total, 0)
		b := ScoreCounts(MetricExactMatch, seed, correct, filled, total, 0)
		if a.Value != b.Value || a.CI95 != b.CI95 {
			t.Fatalf("rerun differs: %+v %+v", a, b)
		}
		if a.CI95[0] > a.Value || a.CI95[1] < a.Value-0.0001 && correct > 0 {
			t.Fatalf("value %v outside %v", a.Value, a.CI95)
		}
	})
}

func TestGateOffline(t *testing.T) {
	champ := Scorecard{Metric: MetricExactMatch, Value: 0.8, CI95: [2]float64{0.7, 0.9}, Rows: 100}
	tests := []struct {
		name     string
		card     Scorecard
		champion *Scorecard
		cap      float64
		want     string
	}{
		{"too few rows", Scorecard{Rows: 5, Value: 1}, &champ, 0, StatusScored},
		{"over the cost cap", Scorecard{Rows: 50, Value: 0.95, CostPerAction: 0.01}, &champ, 0.001, StatusOfflineFailed},
		{"no champion", Scorecard{Rows: 50, Value: 0.1}, nil, 0, StatusOfflinePassed},
		{"below the lower bound", Scorecard{Rows: 50, Value: 0.7}, &champ, 0, StatusOfflineFailed},
		{"above the lower bound", Scorecard{Rows: 50, Value: 0.75}, &champ, 0, StatusOfflinePassed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := GateOffline(tt.card, tt.champion, tt.cap)
			if got != tt.want || reason == "" {
				t.Fatalf("got %s (%s), want %s", got, reason, tt.want)
			}
		})
	}
}

func TestDecideLive(t *testing.T) {
	hold := ArmResult{Outcomes: 1000, Successes: 100}
	tests := []struct {
		name               string
		champion, challger ArmResult
		want               bool
	}{
		{"too few outcomes", ArmResult{Outcomes: 1000, Successes: 150}, ArmResult{Outcomes: 10, Successes: 9}, false},
		{"overlapping lift", ArmResult{Outcomes: 1000, Successes: 150}, ArmResult{Outcomes: 1000, Successes: 160}, false},
		{"clearly above", ArmResult{Outcomes: 1000, Successes: 150}, ArmResult{Outcomes: 1000, Successes: 300}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := DecideLive(tt.champion, tt.challger, hold, 100)
			if got != tt.want || reason == "" {
				t.Fatalf("got %v (%s)", got, reason)
			}
		})
	}
	if iv := LiftInterval(ArmResult{}, ArmResult{}); iv != [2]float64{} {
		t.Fatalf("empty interval %v", iv)
	}
}
