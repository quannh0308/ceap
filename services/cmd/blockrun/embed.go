package main

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	embedMachineEnv = "CEAP_EMBED_MACHINE"
	embedKeyColumn  = "key"
)

// runEmbed plans one embedding of a run's export: the embed machine and its input, for the Map's startExecution.sync.
// It reads the recipe version the run trains, so the columns and their kinds are the ones the profile recorded.
func runEmbed(ctx context.Context, t *runner.TaskInput) (map[string]any, error) {
	if t.Candidate == nil {
		return nil, permanent("an embed task needs its candidate")
	}
	v, err := t.Store().GetVersion(ctx, t.Input.RecipeID, t.Input.RecipeVersion)
	if err != nil {
		return nil, fmt.Errorf("read recipe %s version %d: %w", t.Input.RecipeID, t.Input.RecipeVersion, err)
	}
	r, err := mr.Parse([]byte(v.Body))
	if err != nil {
		return nil, permanent("recipe %s version %d does not parse: %v", t.Input.RecipeID, t.Input.RecipeVersion, err)
	}
	export, _ := t.Candidate.Job["export"].(string)
	input, err := embedInput(r, t.Input.RunID+"-"+t.Candidate.ID, export)
	if err != nil {
		return nil, err
	}
	return map[string]any{"machine": os.Getenv(embedMachineEnv), "input": input}, nil
}

// embedInput is the embed machine's input: the family, the run, the export to read and each non-tabular column with
// its kind. A recipe with no text, image or video input has nothing to embed.
func embedInput(r mr.Recipe, runID, export string) (map[string]any, error) {
	if export == "" {
		return nil, permanent("the embed task has no export to read")
	}
	var cols []string
	for _, f := range r.Features() {
		if f.InputKind != "" && f.InputKind != mr.InputTabular {
			cols = append(cols, f.Column+":"+f.InputKind)
		}
	}
	if len(cols) == 0 {
		return nil, permanent("recipe %s has no text, image or video input to embed", r.RecipeID)
	}
	sort.Strings(cols)
	return map[string]any{"family": r.Family, "runId": runID, "input": export, "columns": strings.Join(cols, ","), "keyColumn": embedKeyColumn}, nil
}
