package api

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// finderRuns is how many finder runs a finder recipe page shows, newest first.
const finderRuns = 10

// finderWrote says what each finder's run writes.
var finderWrote = map[string]string{findings.Forecast: "Wrote the forecast", findings.Segments: "Found the groups",
	findings.Anomalies: "Found the unusual rows", findings.Changes: "Found what changed"}

// finderOf names the finder and dataset a migrated finder recipe runs, or nothing for any other recipe.
func finderOf(r mr.Recipe) (finder, dataset string, ok bool) {
	t, err := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if err != nil {
		return "", "", false
	}
	finder, dataset, ok = strings.Cut(t.Model, "@")
	if _, known := findings.Titles[finder]; !ok || !known || finder == findings.Ideas {
		return "", "", false
	}
	return finder, dataset, true
}

// readFinderRuns reads the runs a finder recipe's finder made on the family's story member, as learn runs of the recipe.
func (s *Server) readFinderRuns(ctx context.Context, f home.Family, r mr.Recipe, recipeVersion int) ([]gen.RecipeRun, error) {
	finder, dataset, ok := finderOf(r)
	if !ok || s.deps.Home.Blobs == nil || len(f.Members) == 0 {
		return nil, nil
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok || p.Dataset != dataset {
		return nil, err
	}
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return nil, err
	}
	var out []gen.RecipeRun
	for v := p.Version; v >= 1 && v > p.Version-pageVersions && len(out) < finderRuns; v-- {
		for _, run := range findings.RunsOf(byVersion[v], finder) {
			if len(out) < finderRuns {
				out = append(out, finderRecipeRun(f, finder, run, recipeVersion))
			}
		}
	}
	return out, nil
}

// finderRecipeRun is one finder run as a learn run: it read the data, ran the finder and judged it by the finder's own
// check, and a passed run goes live with no accept. A finder has no features or target block of its own.
func finderRecipeRun(f home.Family, finder string, run findings.Run, recipeVersion int) gen.RecipeRun {
	state := mr.RunPassed
	out := gen.RecipeRun{Flow: mr.FlowTrain, RunId: run.RunID, RecipeVersion: recipeVersion, Mode: mr.ModeRun}
	if at, err := time.Parse(time.RFC3339, run.At); err == nil {
		out.StartedAt = &at
	}
	rows := run.Rows
	blocks := []gen.RecipeBlockState{
		finderBlock(mr.BlockData, mr.RunPassed, fmt.Sprintf("Read version %d of %s.", run.Version, cmp.Or(f.Name, f.ID)), nil),
		finderBlock(mr.BlockFeatures, "skipped", "The finder builds its own inputs.", nil),
		finderBlock(mr.BlockTarget, "skipped", "A finder learns no target.", nil),
	}
	switch {
	case run.State == "skipped":
		blocks = append(blocks, finderBlock(mr.BlockTrain, "skipped", cmp.Or(strings.TrimSpace(run.Skip), "The finder did not run on this version."), nil))
	case run.State == "failed":
		state = mr.RunFailed
		reason := plain.Failure(cmp.Or(strings.TrimSpace(run.Skip), "The finder failed on this version."))
		out.Error = &reason
		blocks = append(blocks, finderBlock(mr.BlockTrain, mr.RunFailed, reason, nil))
	case run.State != "succeeded":
		state = mr.RunRunning
		blocks = append(blocks[:1], finderBlock(mr.BlockTrain, "running", "The finder is running.", nil))
	default:
		blocks = append(blocks, finderBlock(mr.BlockTrain, mr.RunPassed, fmt.Sprintf("%s: %s rows.", finderWrote[finder], home.FormatCount(rows)), &rows))
		judge, passed := judgeWords(run.Judge)
		if passed {
			judged := finderBlock(mr.BlockJudge, mr.RunPassed, judge, nil)
			v := gen.RecipeBlockStateVerdict(mr.VerdictPassed)
			judged.Verdict = &v
			blocks = append(blocks, judged,
				finderBlock(mr.BlockAccept, mr.RunPassed, "Went live on its own: a finder needs no accept.", nil))
		} else {
			state = mr.RunFailed
			worded := plain.Text(judge)
			out.Error = &worded
			blocks = append(blocks, finderBlock(mr.BlockJudge, mr.RunFailed, judge, nil))
		}
	}
	out.State, out.Blocks = state, blocks
	return out
}

func judgeWords(j *findings.Judge) (string, bool) {
	if j == nil {
		return "The finder wrote no check, so its result is not shown.", false
	}
	if j.Passed {
		return fmt.Sprintf("Passed its check: %s %.2f against a bar of %.2f.", j.Name, j.Value, j.Bar), true
	}
	return fmt.Sprintf("Did not pass its check: %s %.2f against a bar of %.2f, so its result is not shown.", j.Name, j.Value, j.Bar), false
}

func finderBlock(block, state, sentence string, out *int64) gen.RecipeBlockState {
	sentence = plain.Text(sentence)
	return gen.RecipeBlockState{Block: block, State: state, Sentence: &sentence, Out: out}
}
