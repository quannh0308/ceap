package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// stateWords is a recipe's state line, by one rule the recipe list, the recipe page and the page check share: from its
// live pointer, its newest learn run's judge, the model facts the hidden reason and the Pipeline read, and its newest
// measure's verdict. A recipe that scores with its family's outcome model names that model only when one was learned.
func stateWords(r mr.Recipe, live *gen.RecipeLive, runs []gen.RecipeRun, m modelFacts) string {
	if live == nil {
		return "Not live yet: it runs only after you accept it."
	}
	if judge, failed := latestJudge(runs); failed {
		return "Live, but its latest model did not pass its check: " + judgeReason(judge)
	}
	if m.failed != "" {
		return "Live, no model in use yet: CEAP learned a model once, and it did not pass its checks: " + reasonWords(strings.TrimSuffix(m.failed, ".")) + "."
	}
	if m.outcome != "" && !m.learned {
		return "Live, no model in use yet: " + reasonWords(m.noModelWhy()) + "."
	}
	model := fmt.Sprintf("model %d", live.ModelVersion)
	if train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain)); live.ModelVersion == 0 && train.Model != "" {
		model = "with the model CEAP learned for this data"
	} else if live.ModelVersion == 0 {
		model = "no trained model yet"
	}
	return fmt.Sprintf("Live: version %d, %s.", live.RecipeVersion, model) + measureVerdictWords(runs)
}

// judgeReason is a judge line without its pass or fail lead and its tail, as a state line quotes it.
func judgeReason(line string) string {
	line = strings.TrimPrefix(strings.TrimPrefix(line, "Did not pass its check: "), "Did not pass its check, ")
	line = strings.TrimSuffix(strings.TrimSuffix(line, "."), ", so its result is not shown")
	if line == "" {
		return "its check failed."
	}
	return line + "."
}

// measureVerdictWords says how the newest measured run did against its baseline, or nothing when no measure has a
// verdict yet.
func measureVerdictWords(runs []gen.RecipeRun) string {
	var newest *gen.RecipeRun
	var verdict string
	for i := range runs {
		r := &runs[i]
		for j := range r.Blocks {
			b := &r.Blocks[j]
			if b.Block != mr.BlockMeasure || b.Verdict == nil {
				continue
			}
			if newest == nil || r.StartedAt != nil && newest.StartedAt != nil && r.StartedAt.After(*newest.StartedAt) {
				newest, verdict = r, string(*b.Verdict)
			}
		}
	}
	switch verdict {
	case "lost":
		return " Its last measure did worse than the baseline."
	case "beat":
		return " Its last measure beat the baseline."
	}
	return ""
}

// runWords is what wording a run's lines needs from its recipe: the units' noun and which way its picks should move.
type runWords struct {
	units    string
	wantHigh bool
	classify bool
}

func runWordsOf(r mr.Recipe, noun string) runWords {
	s, _ := mr.Settings[mr.SelectSettings](r.Block(mr.BlockSelect))
	low := s.Rule == mr.SelectBottomN || s.Rule == mr.SelectBottomNGroup || s.Rule == mr.SelectAtMost
	return runWords{units: cmp.Or(noun, mr.UnitPlural(r.Unit.Kind)), wantHigh: !low, classify: r.Purpose == mr.PurposeClassify}
}

var measureMove = regexp.MustCompile(`([+-]?\d+(?:\.\d+)?)(?:%| percentage points| points)? (more|fewer|faster|slower|less|higher|lower)\b`)

// cmpVerdict is a measure block's verdict: the one its run recorded, or, for a run recorded before verdicts were kept,
// the one its own line gives by the same rule, a move the way the recipe's picks should move beats the baseline.
func cmpVerdict(stored, block, line string, wantHigh bool) string {
	if stored != "" || block != mr.BlockMeasure {
		return stored
	}
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "worse than the baseline"):
		return "lost"
	case strings.Contains(low, "better than the baseline"):
		return "beat"
	}
	m := measureMove.FindStringSubmatch(low)
	if m == nil {
		return ""
	}
	up := map[string]bool{"more": true, "faster": true, "higher": true}[m[2]] != strings.HasPrefix(m[1], "-")
	if up == wantHigh {
		return "beat"
	}
	return "lost"
}

// readJudge reads a learn run's judge output again: its verdict by the one verdict rule, for a run recorded before
// verdicts were kept, and for a classify judge its words, so an older run reads by the same rules as a new one.
func (s *Server) readJudge(ctx context.Context, d RecipeDeps, run *mr.Run, out *gen.RecipeRun, classify bool) {
	st, ok := run.Blocks[mr.BlockJudge]
	if !ok || st.OutputKey == "" || d.Outputs == nil || st.Verdict != "" && !classify {
		return
	}
	raw, err := d.Outputs.ReadOutput(ctx, st.OutputKey)
	if err != nil {
		return
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	metrics, _ := env.Data["metrics"].(map[string]any)
	words := ""
	if classify {
		words = mr.ClassifyJudgeWords(metrics)
	}
	verdict := cmp.Or(st.Verdict, mr.VerdictOf(env.Data))
	for i := range out.Blocks {
		b := &out.Blocks[i]
		if b.Block != mr.BlockJudge {
			continue
		}
		if words != "" {
			b.Sentence = &words
		}
		if verdict != "" {
			v := gen.RecipeBlockStateVerdict(verdict)
			b.Verdict = &v
		}
	}
}
