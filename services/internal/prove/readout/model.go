package readout

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	DefaultAskBudget = 20
	holdoutOrderSQL  = `SELECT o.gap_id, coalesce(cast(g.score AS varchar), ''), o.success FROM outcomes o JOIN gaps g ON o.run_id = g.run_id AND o.gap_id = g.gap_id ` +
		`WHERE o.program = ? AND o.run_day BETWEEN CAST(? AS DATE) AND CAST(? AS DATE) AND o.final AND o.arm = 'holdout'`
)

type Champion struct {
	Version             int
	OfflineGainAtBudget float64
}

type ModelSection struct {
	Version               int
	OfflineGainAtBudget   float64
	K                     int
	ModelValue, RuleValue float64
	HoldoutGainAtBudget   *float64
	Replayed              bool
	ReplayAUC             *float64
}

type scoredOutcome struct {
	GapID   string
	Score   float64
	Success bool
}

func valueAtK(rows []scoredOutcome, k int) float64 {
	top := rows[:min(k, len(rows))]
	if len(top) == 0 {
		return 0
	}
	hits := 0
	for _, r := range top {
		if r.Success {
			hits++
		}
	}
	return float64(hits) / float64(len(top))
}

func compareOrders(rows []scoredOutcome, k int) (model, rule float64) {
	byRule := slices.Clone(rows)
	slices.SortStableFunc(byRule, func(x, y scoredOutcome) int { return cmp.Compare(x.GapID, y.GapID) })
	byModel := slices.Clone(byRule)
	slices.SortStableFunc(byModel, func(x, y scoredOutcome) int { return cmp.Compare(y.Score, x.Score) })
	return valueAtK(byModel, k), valueAtK(byRule, k)
}

func parseScoredRows(rows []Row) ([]scoredOutcome, error) {
	out := make([]scoredOutcome, 0, len(rows))
	for _, row := range rows {
		if err := checkWidth(row, 3); err != nil {
			return nil, err
		}
		score := -1.0
		if row[1] != "" {
			v, err := strconv.ParseFloat(row[1], 64)
			if err != nil {
				return nil, fmt.Errorf("%w: score %q", ErrBadRow, row[1])
			}
			score = v
		}
		out = append(out, scoredOutcome{GapID: row[0], Score: score, Success: row[2] == "true"})
	}
	return out, nil
}

func readModel(ctx context.Context, q QueryRunner, params []string, p program.Spec, c Champion, replayAUC *float64) (*ModelSection, error) {
	rows, err := q.RunQuery(ctx, holdoutOrderSQL, params)
	if err != nil {
		return nil, fmt.Errorf("read the holdout order: %w", err)
	}
	scored, err := parseScoredRows(rows)
	if err != nil {
		return nil, err
	}
	k := p.Rank.BudgetPerDay
	if k <= 0 {
		k = DefaultAskBudget
	}
	m := &ModelSection{Version: c.Version, OfflineGainAtBudget: c.OfflineGainAtBudget, K: k, ReplayAUC: replayAUC, Replayed: replayAUC != nil}
	m.ModelValue, m.RuleValue = compareOrders(scored, k)
	if m.RuleValue > 0 {
		gain := round((m.ModelValue - m.RuleValue) / m.RuleValue)
		m.HoldoutGainAtBudget = &gain
	}
	return m, nil
}
