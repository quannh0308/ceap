package program

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
)

const ModelOwnedCode = "model_owned_by_other_program"

var ErrModelOwned = errors.New(ModelOwnedCode)

type ModelOwners interface {
	OwnerOfModel(ctx context.Context, model string) (string, error)
}

func ValidateRank(ctx context.Context, s Spec, dir fs.FS, owners ModelOwners) ([]Problem, error) {
	if s.Rank == nil {
		return nil, nil
	}
	var r report
	checkRankFeatures(&r, s.Rank.Features, dir)
	if s.Rank.MinGainAtBudget < 0 || s.Rank.BudgetPerDay < 0 {
		r.addProblem("rank", "min_gain_at_budget and budget_per_day must be 0 or more")
	}
	owner, err := owners.OwnerOfModel(ctx, s.Rank.Model)
	if err != nil {
		return nil, fmt.Errorf("validate rank %s: %w", s.Rank.Model, err)
	}
	if owner != "" && owner != s.Program {
		return sortProblems(r.problems), fmt.Errorf("model %s belongs to %s: %w", s.Rank.Model, owner, ErrModelOwned)
	}
	return sortProblems(r.problems), nil
}

func checkRankFeatures(r *report, name string, dir fs.FS) {
	if name == "" {
		return
	}
	if !gapsFilePattern.MatchString(name) {
		r.addProblem("rank.features", "must name a .sql file that matches %s", GapsFileRule)
		return
	}
	text, err := fs.ReadFile(dir, name)
	if err != nil {
		r.addProblem("rank.features", "names %s, which is not in the program folder", name)
		return
	}
	scan := scanSQL(string(text))
	if len(scan.words) == 0 || !slices.Contains(statementKeywords, scan.words[0]) || scan.statements > 1 {
		r.addProblem("rank.features", "must be one SELECT statement")
	}
}
