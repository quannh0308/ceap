package readout

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

func parseInts(row Row, from int) ([]int, error) {
	out := make([]int, 0, len(row)-from)
	for _, cell := range row[from:] {
		n, err := strconv.Atoi(cell)
		if err != nil {
			return nil, fmt.Errorf("%w: %q: %w", ErrBadRow, cell, err)
		}
		out = append(out, n)
	}
	return out, nil
}

func checkWidth(row Row, width int) error {
	if len(row) != width {
		return fmt.Errorf("%w: %d fields, want %d", ErrBadRow, len(row), width)
	}
	return nil
}

func readArms(ctx context.Context, q QueryRunner, params []string, extra string, r *Readout) error {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(armsSQL, extra), params)
	if err != nil {
		return fmt.Errorf("read the arms of %s: %w", r.ProgramID, err)
	}
	r.Arms = map[string]ArmStats{armTreated: {}, armHoldout: {}}
	for _, row := range rows {
		if err := checkWidth(row, 4); err != nil {
			return err
		}
		n, err := parseInts(row[:3], 1)
		if err != nil {
			return err
		}
		r.Arms[row[0]] = ArmStats{Outcomes: n[0], Successes: n[1], Rate: rate(n[1], n[0])}
		r.Replayed = r.Replayed || row[3] == "true"
	}
	return nil
}

func readKinds(ctx context.Context, q QueryRunner, params []string, extra string) ([]KindStats, error) {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(kindsSQL, extra), params)
	if err != nil {
		return nil, fmt.Errorf("read the action kinds: %w", err)
	}
	kinds := make([]KindStats, 0, len(rows))
	for _, row := range rows {
		if err := checkWidth(row, 3); err != nil {
			return nil, err
		}
		n, err := parseInts(row, 1)
		if err != nil {
			return nil, err
		}
		k := KindStats{Kind: row[0], Executed: n[0], SuccessRate: rate(n[1], n[0])}
		if k.Kind == kindAsk {
			per := math.Round(1000 * float64(n[1]) / float64(max(n[0], 1)))
			k.AnswersPer1000 = &per
		}
		kinds = append(kinds, k)
	}
	return kinds, nil
}

func readShare(ctx context.Context, q QueryRunner, params []string, extra string, target float64, r *Readout) error {
	rows, err := q.RunQuery(ctx, fmt.Sprintf(subjectsSQL, extra), params)
	if err != nil {
		return fmt.Errorf("read the holdout share: %w", err)
	}
	subjects := map[string]int{}
	for _, row := range rows {
		if err := checkWidth(row, 2); err != nil {
			return err
		}
		n, err := parseInts(row, 1)
		if err != nil {
			return err
		}
		subjects[row[0]] = n[0]
	}
	treated, holdout := subjects[armTreated]+subjects[armChallenger], subjects[armHoldout]
	r.HoldoutShare = HoldoutShare{Target: target, Actual: rate(holdout, treated+holdout)}
	r.Warnings = append(r.Warnings, checkHoldoutShare(target, treated, holdout)...)
	return nil
}

func readBudget(ctx context.Context, q QueryRunner, params []string, p program.Spec) ([]BudgetUse, error) {
	if len(p.Arbitration.Budget) == 0 {
		return []BudgetUse{}, nil
	}
	rows, err := q.RunQuery(ctx, budgetSQL, params)
	if err != nil {
		return nil, fmt.Errorf("read the budget use: %w", err)
	}
	if len(rows) != 1 || len(rows[0]) != 2 {
		return nil, fmt.Errorf("budget use: %w: %d rows", ErrBadRow, len(rows))
	}
	n, err := parseInts(rows[0], 0)
	if err != nil {
		return nil, err
	}
	out := make([]BudgetUse, 0, len(p.Arbitration.Budget))
	for _, key := range slices.Sorted(maps.Keys(p.Arbitration.Budget)) {
		out = append(out, BudgetUse{Key: key, Used: n[0], Deferred: n[1]})
	}
	return out, nil
}

func buildAutofill(p program.Spec, masked []chooser.MaskedCheck, treated ArmStats, kinds []KindStats) *Autofill {
	if !hasAutofill(p) {
		return nil
	}
	a := &Autofill{}
	correct := 0
	for _, m := range masked {
		a.Checked += m.Filled
		correct += m.Correct
	}
	a.MaskedAccuracy = rate(correct, a.Checked)
	fills := 0.0
	for _, k := range kinds {
		if k.Kind == kindAutoFill {
			fills = k.SuccessRate * float64(k.Executed)
		}
	}
	if treated.Outcomes > 0 {
		other := float64(treated.Successes) - fills
		a.ExpectedCorrectRate = round((other + fills*a.MaskedAccuracy) / float64(treated.Outcomes))
	}
	return a
}

func buildGrounded(masked []chooser.MaskedCheck) *Grounded {
	if len(masked) == 0 {
		return nil
	}
	g := &Grounded{}
	correct, sent := 0, 0
	for _, m := range masked {
		g.Checked += m.Filled
		correct += m.Correct
		sent += m.Masked
	}
	g.MaskedAccuracy, g.Coverage = rate(correct, g.Checked), rate(g.Checked, sent)
	return g
}

func hasAutofill(p program.Spec) bool {
	for i := range p.Actions {
		a := &p.Actions[i]
		if a.Kind == kindAutoFill {
			return true
		}
	}
	return false
}
