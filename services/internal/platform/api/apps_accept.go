package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// madeByExperiment is how the experiment flow's promote marks the version it writes after the contract check and the
// holdout test passed.
const madeByExperiment = "experiment"

// checkSwapJudged refuses a direct Accept of a version whose code block differs from the live one, unless an
// experiment wrote that version: a swapped block goes live only after its contract check and holdout test.
func (s *Server) checkSwapJudged(ctx context.Context, d RecipeDeps, recipeID string, version int, live mr.Live) error {
	v, err := d.Store.GetVersion(ctx, recipeID, version)
	if err != nil {
		return err
	}
	if v.MadeHow == madeByExperiment {
		return nil
	}
	proposed, err := v.Recipe()
	if err != nil {
		return err
	}
	var current mr.Recipe
	if live.RecipeVersion > 0 {
		lv, err := d.Store.GetVersion(ctx, recipeID, live.RecipeVersion)
		if err != nil {
			return err
		}
		if current, err = lv.Recipe(); err != nil {
			return err
		}
	}
	if changed := changedCode(proposed, current); len(changed) > 0 {
		return &dataset.FieldError{Field: "recipeVersion", Reason: fmt.Sprintf(
			"version %d swaps in code for %s; run the experiment on it, and accept the version it promotes once the contract check and the holdout test pass",
			version, strings.Join(changed, ", "))}
	}
	return nil
}

// changedCode are the code blocks of the proposed recipe that the current one does not hold as they are.
func changedCode(proposed, current mr.Recipe) []string {
	var out []string
	for name, b := range proposed.Blocks {
		if b.Source != mr.SourceCode {
			continue
		}
		a, _ := json.Marshal(b)
		c, _ := json.Marshal(current.Blocks[name])
		if !bytes.Equal(a, c) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
