package api

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

const recipePageCheck = "page-"

// checkRecipePage is CEAP's own check of the recipe page it is about to serve, on any family: no line shows a raw
// form, a live recipe whose latest model did not pass its check says so in its state line, and a judge's line names
// every condition of its bar. The result is recorded under the family, where its Quality page shows it, and a page
// that reads well again clears it.
func (s *Server) checkRecipePage(ctx context.Context, family, title string, out *gen.RecipeDetail) {
	store := s.deps.Recipes.Store
	if store == nil || isTestRecipe(out.Recipe["recipeId"].(string), title) {
		return
	}
	hits := recipePageHits(out)
	id := recipePageCheck + fmt.Sprint(out.Recipe["recipeId"])
	var err error
	if len(hits) == 0 {
		err = store.DeletePageCheck(ctx, family, id)
	} else {
		err = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: title, Hits: hits, At: s.deps.Now().UTC(), Kind: "page"})
	}
	if err != nil {
		slog.WarnContext(ctx, "recipe page check not recorded", "recipe", id, "error", err)
	}
}

func recipePageHits(out *gen.RecipeDetail) []string {
	hits := pageLeakHits(out)
	if judge, failed := latestJudge(out.Runs); out.Live != nil && failed && (out.State == nil || !strings.Contains(*out.State, "did not pass")) {
		hits = append(hits, fmt.Sprintf("The recipe is live, but its latest model did not pass its check (%s), and its state line does not say so.", judge))
	}
	return append(hits, judgeConditionHits(out)...)
}

// pageLeakHits are the raw forms left in the lines a recipe page shows, each named once.
func pageLeakHits(out *gen.RecipeDetail) []string {
	var hits []string
	seen := map[string]bool{}
	leak := func(where string, line *string) {
		if line == nil {
			return
		}
		for _, l := range plain.PageLeaks(*line) {
			if h := fmt.Sprintf("The %s shows a %s, %q.", where, l.Kind, l.Text); !seen[h] {
				seen[h] = true
				hits = append(hits, h)
			}
		}
	}
	for i := range out.Words {
		leak(out.Words[i].Block+" block's words", &out.Words[i].Sentence)
	}
	for i := range out.Runs {
		r := &out.Runs[i]
		leak("failure of a "+r.Flow+" run", r.Error)
		for j := range r.Blocks {
			leak(r.Blocks[j].Block+" block's last run", r.Blocks[j].Sentence)
		}
	}
	leak("state line", out.State)
	return hits
}

// latestJudge is the newest learn run's judge line and whether that judge failed.
func latestJudge(runs []gen.RecipeRun) (string, bool) {
	var newest *gen.RecipeRun
	for i := range runs {
		r := &runs[i]
		if r.Flow != mr.FlowTrain || r.State == "running" || r.State == "waiting" {
			continue
		}
		if newest == nil || r.StartedAt != nil && newest.StartedAt != nil && r.StartedAt.After(*newest.StartedAt) {
			newest = r
		}
	}
	if newest == nil {
		return "", false
	}
	for _, b := range newest.Blocks {
		if b.Block == mr.BlockJudge && b.Sentence != nil {
			return *b.Sentence, b.State == mr.RunFailed
		}
	}
	return "", false
}

var barParts = regexp.MustCompile(`(?i)\b(rank|calibration|top 10%|recall|brier|wape|miss)`)

// judgeConditionHits finds a judge line that leaves out a condition of the bar the recipe's words say it is judged by.
func judgeConditionHits(out *gen.RecipeDetail) []string {
	bar := ""
	for _, w := range out.Words {
		if w.Block == mr.BlockJudge {
			bar = w.Sentence
		}
	}
	line, _ := latestJudge(out.Runs)
	if bar == "" || line == "" {
		return nil
	}
	var missing []string
	low := strings.ToLower(line)
	for _, m := range barParts.FindAllString(strings.ToLower(bar), -1) {
		words := judgeWord[m]
		if !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(low, w) }) && !slices.Contains(missing, words[0]) {
			missing = append(missing, words[0])
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("The judge's bar names %s, but its last result line does not report %s.", strings.Join(missing, " and "),
		map[bool]string{true: "it", false: "them"}[len(missing) == 1])}
}

// judgeWord is the word a judge line uses for each condition its bar names.
var judgeWord = map[string][]string{"rank": {"rule"}, "calibration": {"calibration"}, "top 10%": {"top 10%"}, "recall": {"recall"},
	"brier": {"brier"}, "wape": {"off by", "gain over"}, "miss": {"off by", "gain over"}}
