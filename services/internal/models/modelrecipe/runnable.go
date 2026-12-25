package modelrecipe

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

// RunProblems is every check a run makes on the recipe's own shape before it spends: each block CEAP does not own is a
// stored version that writes its block's contract (the chain check), the recipe compiles (the data block), and a column
// outcome names a time column and real column names (the train job's spec check). Save, the recipe check and the run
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

// WithPlan keeps the family's table plan in the data block of an event-label recipe that names none, as CEAP's own
// recipes do, since the run compiles the recipe with no family at hand.
func WithPlan(r Recipe, fresh brain.Plan) (Recipe, error) {
	d, err := Settings[DataSettings](r.Block(BlockData))
	if err != nil || d.Plan != nil {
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
