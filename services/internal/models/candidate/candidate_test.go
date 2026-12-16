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
	champ := Scorecard{Metric: MetricExactMatch, Value: 0.3, CI95: [2]float64{0.27, 0.32}, Rows: 1000}
	strong := Scorecard{Rows: 200, Value: 0.95, CI95: [2]float64{0.92, 0.98}, CostPerAction: 0.0002, CostPerCorrect: 0.00021}
	tests := []struct {
		name     string
		card     Scorecard
		champion *Scorecard
		spend    Spend
		want     string
	}{
		{"too few rows", Scorecard{Rows: 5, Value: 1}, &champ, Spend{}, StatusScored},
		{"no champion", Scorecard{Rows: 50, Value: 0.1}, nil, Spend{}, StatusOfflinePassed},
		{"value above champion but interval overlaps", Scorecard{Rows: 50, Value: 0.35, CI95: [2]float64{0.31, 0.4}}, &champ, Spend{}, StatusOfflineFailed},
		{"interval above champion, free", Scorecard{Rows: 50, Value: 0.6, CI95: [2]float64{0.5, 0.7}}, &champ, Spend{}, StatusOfflinePassed},
		{"interval above, fits the cap", strong, &champ, Spend{CapUSD: 2, DailyVolume: 1000}, StatusOfflinePassed},
		{"interval above, over the cap", strong, &champ, Spend{CapUSD: 0.1, DailyVolume: 1000}, StatusOfflineFailed},
		{"costs money and no cap", strong, &champ, Spend{DailyVolume: 10}, StatusOfflineFailed},
		{"costs money and never right", Scorecard{Rows: 50, Value: 0, CostPerAction: 0.01}, nil, Spend{CapUSD: 5, DailyVolume: 1}, StatusOfflineFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := GateOffline(tt.card, tt.champion, tt.spend)
			if got != tt.want || reason == "" {
				t.Fatalf("got %s (%s), want %s", got, reason, tt.want)
			}
		})
	}
}

func TestCostPerCorrect(t *testing.T) {
	card := ScoreCounts(MetricExactMatch, "s", 19, 20, 20, 0.0002)
	if card.CostPerCorrect != 0.00021053 {
		t.Fatalf("cost per correct %v", card.CostPerCorrect)
	}
	if free := ScoreCounts(MetricExactMatch, "s", 0, 0, 20, 0); free.CostPerCorrect != 0 {
		t.Fatalf("free method %v", free.CostPerCorrect)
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
		{"overlapping uplift", ArmResult{Outcomes: 1000, Successes: 150}, ArmResult{Outcomes: 1000, Successes: 160}, false},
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
	if iv := UpliftInterval(ArmResult{}, ArmResult{}); iv != [2]float64{} {
		t.Fatalf("empty interval %v", iv)
	}
}
