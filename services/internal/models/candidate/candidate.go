package candidate

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	KindModel      = "model"
	KindFillMethod = "fill_method"
	KindPrompt     = "prompt"

	StatusScored        = "scored"
	StatusOfflinePassed = "offline_passed"
	StatusOfflineFailed = "offline_failed"
	StatusLive          = "live"
	StatusChampion      = "champion"
	StatusRejected      = "rejected"

	MetricExactMatch   = "exact_match"
	MetricGainAtBudget = "gain_at_budget"
	BootstrapDraws     = 1000
	MinSetRows         = 20
)

type Scorecard struct {
	Metric         string     `json:"metric" dynamodbav:"metric"`
	Value          float64    `json:"value" dynamodbav:"value"`
	CI95           [2]float64 `json:"ci95" dynamodbav:"ci95"`
	Rows           int        `json:"rows" dynamodbav:"rows"`
	Failed         int        `json:"failed" dynamodbav:"failed"`
	Coverage       float64    `json:"coverage" dynamodbav:"coverage"`
	CostPerAction  float64    `json:"costPerAction" dynamodbav:"costPerAction"`
	CostPerCorrect float64    `json:"costPerCorrect" dynamodbav:"costPerCorrect"`
	P95Ms          *float64   `json:"p95Ms,omitempty" dynamodbav:"p95Ms,omitempty"`
	AUC            *float64   `json:"auc,omitempty" dynamodbav:"auc,omitempty"`
}

type Candidate struct {
	Program   string    `json:"program" dynamodbav:"program"`
	Kind      string    `json:"kind" dynamodbav:"kind"`
	ID        string    `json:"id" dynamodbav:"id"`
	Status    string    `json:"status" dynamodbav:"status"`
	Reason    string    `json:"reason" dynamodbav:"reason"`
	EvalSet   string    `json:"evalSet" dynamodbav:"evalSet"`
	ScoredAt  string    `json:"scoredAt" dynamodbav:"scoredAt"`
	LiveArm   string    `json:"liveArm,omitempty" dynamodbav:"liveArm,omitempty"`
	Scorecard Scorecard `json:"scorecard" dynamodbav:"scorecard"`
	Spend     Spend     `json:"-" dynamodbav:"-"`
}

type Outcome struct {
	Correct, Failed bool
	CostUSD         float64
	Ms              float64
}

func ScoreOutcomes(metric, seed string, rows []Outcome) Scorecard {
	card := Scorecard{Metric: metric, Rows: len(rows)}
	if len(rows) == 0 {
		return card
	}
	correct, filled, cost := 0, 0, 0.0
	var ms []float64
	for _, r := range rows {
		correct += btoi(r.Correct)
		filled += btoi(!r.Failed)
		card.Failed += btoi(r.Failed)
		cost += r.CostUSD
		if r.Ms > 0 {
			ms = append(ms, r.Ms)
		}
	}
	card.Value = round(float64(correct) / float64(len(rows)))
	card.Coverage = round(float64(filled) / float64(len(rows)))
	card.CostPerAction = math.Round(cost/float64(len(rows))*1e8) / 1e8
	if correct > 0 {
		card.CostPerCorrect = math.Round(cost/float64(correct)*1e8) / 1e8
	}
	card.CI95 = Bootstrap(correct, len(rows), seed)
	if len(ms) > 0 {
		p := Percentile(ms, 0.95)
		card.P95Ms = &p
	}
	return card
}

func ScoreCounts(metric, seed string, correct, filled, total int, costPerAction float64) Scorecard {
	rows := make([]Outcome, total)
	for i := range rows {
		rows[i] = Outcome{Correct: i < correct, Failed: i >= filled, CostUSD: costPerAction}
	}
	return ScoreOutcomes(metric, seed, rows)
}

func Bootstrap(correct, total int, seed string) [2]float64 {
	if total == 0 {
		return [2]float64{}
	}
	sum := sha256.Sum256([]byte("bootstrap|" + seed))
	rng := rand.New(rand.NewPCG(binary.BigEndian.Uint64(sum[:8]), binary.BigEndian.Uint64(sum[8:16])))
	p := float64(correct) / float64(total)
	means := make([]float64, BootstrapDraws)
	for d := range means {
		hits := 0
		for range total {
			hits += btoi(rng.Float64() < p)
		}
		means[d] = float64(hits) / float64(total)
	}
	return [2]float64{round(Percentile(means, 0.025)), round(Percentile(means, 0.975))}
}

func Percentile(values []float64, q float64) float64 {
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[min(max(i, 0), len(sorted)-1)]
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func round(v float64) float64 { return math.Round(v*10000) / 10000 }
