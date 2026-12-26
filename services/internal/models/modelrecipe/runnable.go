package modelrecipe

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"log/slog"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

// RunProblems is every check a run makes on the recipe's own shape before it spends: each block CEAP does not own is a
// stored version that writes its block's contract (the chain check), the recipe compiles (the data block), and a column
// outcome names a time column and real column names (the train job's spec check). PinProblems is its pair for the
// data versions a block names, and every caller with the store runs both. Save, the recipe check and the run
// all call it, so a recipe that saves cleanly is never refused later for its shape.
func RunProblems(r Recipe, stored BlockContracts) []Problem {
	var problems []Problem
	names := make([]string, 0, len(r.Blocks))
	for name := range r.Blocks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if c, ok := contracts[name]; ok {
			problems = append(problems, swappedFits(r, name, c, stored)...)
		}
	}
	return append(problems, ShapeProblems(r)...)
}

// ShapeProblems is the part of RunProblems that needs no store: the recipe compiles, and a column outcome names a time
// column and real column names. The run's own start check runs it beside the chain check.
func ShapeProblems(r Recipe) []Problem {
	c, err := Compile(r)
	if err != nil {
		return []Problem{{Field: "blocks.target", Reason: strings.TrimPrefix(err.Error(), "compile "+r.RecipeID+": ")}}
	}
	if c.Brain != nil {
		if reason := c.Brain.CheckShape(); reason != "" {
			return []Problem{{Field: "blocks.data", Reason: reason}}
		}
	}
	return nil
}

// StoredBlocks are the block versions a save stores beside the recipe version: every block CEAP does not own, so the
// chain check of a later run finds each one.
func StoredBlocks(r Recipe) []BlockVersion {
	var out []BlockVersion
	for name, b := range r.Blocks {
		c, ok := contracts[name]
		if !ok || b.Source == SourceDefault {
			continue
		}
		body, _ := json.Marshal(b)
		out = append(out, BlockVersion{Block: name, Version: b.Version, Body: string(body), Contract: c.Contract})
	}
	slices.SortFunc(out, func(a, b BlockVersion) int { return strings.Compare(a.Block, b.Block) })
	return out
}

// SavedContracts answers the chain check for a recipe about to be saved: a block the save stores writes its own
// block's contract, and any other version is read from the store.
func SavedContracts(r Recipe, stored BlockContracts) BlockContracts {
	saving := map[string]int{}
	for _, b := range StoredBlocks(r) {
		saving[b.Block] = b.Version
	}
	return func(block string, version int) (string, error) {
		if v, ok := saving[block]; ok && v == version {
			return contracts[block].Contract, nil
		}
		return stored(block, version)
	}
}

// WithPlan keeps the family's table plan, at its tables' current versions, in the data block of an event-label recipe,
// as CEAP's own recipes do: the run compiles the recipe with no family at hand, and a save never keeps a plan on data
// versions that are no longer current. The plan is CEAP's, so no prompt or person sets it.
func WithPlan(r Recipe, fresh brain.Plan) (Recipe, error) {
	d, err := Settings[DataSettings](r.Block(BlockData))
	if err != nil {
		return r, err
	}
	tables := fresh
	tables.Outcomes = nil
	d.Plan = &tables
	raw, err := json.Marshal(d)
	if err != nil {
		return r, fmt.Errorf("keep the plan in %s: %w", r.RecipeID, err)
	}
	out := r
	out.Blocks = map[string]Block{}
	for k, v := range r.Blocks {
		out.Blocks[k] = v
	}
	b := r.Block(BlockData)
	if b.Version == 0 {
		b = Block{Source: SourceDefault, Version: 1}
	}
	b.Settings = raw
	out.Blocks[BlockData] = b
	return out, nil
}

// CurrentVersion is a table's current data version, as the store records it.
type CurrentVersion func(table string) (int, error)

// Pin is one data version a block of the recipe reads by number.
type Pin struct {
	Block   string
	Table   string
	Version int
}

// Pins are the data versions a recipe's blocks name by number: the data block's table and its plan's tables, the
// target's label table and a custom outcome's table. The run reads exactly these versions.
func Pins(r Recipe) []Pin {
	var out []Pin
	add := func(block, table string, version int) {
		if version > 0 {
			out = append(out, Pin{Block: block, Table: cmp.Or(table, r.Table), Version: version})
		}
	}
	d, _ := Settings[DataSettings](r.Block(BlockData))
	add(BlockData, d.Table, d.Version)
	if d.Plan != nil {
		for _, t := range []*brain.Table{d.Plan.Orders, d.Plan.Lines, d.Plan.People, d.Plan.Reviews, d.Plan.Products} {
			if t != nil {
				add(BlockData, t.Dataset, t.Version)
			}
		}
	}
	t, _ := Settings[TargetSettings](r.Block(BlockTarget))
	add(BlockTarget, t.Table, t.Version)
	if t.PlanOutcome != nil && t.PlanOutcome.Custom != nil {
		add(BlockTarget, t.PlanOutcome.Custom.Table, t.PlanOutcome.Custom.Version)
	}
	return out
}

// PinProblems refuses a block that reads a data version other than its table's current one: the run would read rows
// that are not the table's data now, or that are no longer kept. A table the store has no version of is the data
// block's own refusal, so it is not repeated here.
func PinProblems(r Recipe, current CurrentVersion) []Problem {
	if current == nil {
		return nil
	}
	var problems []Problem
	seen := map[Pin]bool{}
	for _, p := range Pins(r) {
		if seen[p] {
			continue
		}
		seen[p] = true
		now, err := current(p.Table)
		field := "blocks." + p.Block
		switch {
		case errors.Is(err, ErrNotFound):
			continue
		case err != nil:
			slog.Error("a recipe check could not read a data version", "table", p.Table, "error", err.Error())
			problems = append(problems, Problem{Field: field, Reason: fmt.Sprintf("the current data version of %s cannot be read: %s", p.Table, plain.CauseWords(err.Error()))})
		case now != p.Version:
			problems = append(problems, Problem{Field: field, Reason: fmt.Sprintf("the %s block reads %s version %d, and the current data version of %s is %d; set version %d", p.Block, p.Table, p.Version, p.Table, now, now)})
		}
	}
	return problems
}
