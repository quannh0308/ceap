package api

import (
	"context"
	"encoding/json"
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
func (s *Server) checkRecipePage(ctx context.Context, family, title string, out *gen.RecipeDetail, w runWords, m modelFacts, noun string) {
	store := s.deps.Recipes.Store
	if store == nil || isTestRecipe(out.Recipe["recipeId"].(string), title) {
		return
	}
	state := ""
	if out.State != nil {
		state = *out.State
	}
	hits := append(recipePageHits(out, w.units), stateHits(state, m)...)
	hits = append(hits, s.refusedLiveHits(ctx, family, out)...)
	hits = append(hits, s.unitHits(ctx, family, out)...)
	if noun != "" && w.units != noun {
		hits = append(hits, fmt.Sprintf("The recipe counts what it picks as %s, but the outcome it learns is about %s.", w.units, noun))
	}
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

// refusedLiveHits is CEAP's check that a live recipe still passes the save checks a new recipe must pass, so a rule
// learned since its filing, such as what data its blocks can read, reaches the recipes CEAP filed before it.
func (s *Server) refusedLiveHits(ctx context.Context, family string, out *gen.RecipeDetail) []string {
	if out.Live == nil {
		return nil
	}
	raw, err := json.Marshal(out.Recipe)
	if err != nil {
		return nil
	}
	r, err := mr.Parse(raw)
	if err != nil {
		return nil
	}
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return nil
	}
	var hits []string
	for _, p := range slices.Concat(mr.Check(r, factsOf(f)), mr.ProfileProblems(r, personalProfiles(f))) {
		if p.Field == "table" {
			hits = append(hits, "The recipe is live, but the save checks now refuse it: "+p.Reason+".")
		}
	}
	return hits
}

// unitHits is CEAP's check that a recipe's unit words name what its key names, on any family: a recipe that calls
// its picks people while its key names no person, or another entity, reads wrong on every page that counts them.
func (s *Server) unitHits(ctx context.Context, family string, out *gen.RecipeDetail) []string {
	raw, err := json.Marshal(out.Recipe)
	if err != nil {
		return nil
	}
	r, err := mr.Parse(raw)
	if err != nil {
		return nil
	}
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return nil
	}
	if words := mr.UnitMismatch(r, factsOf(f).Units); words != "" {
		return []string{words}
	}
	return nil
}

func recipePageHits(out *gen.RecipeDetail, noun string) []string {
	hits := pageLeakHits(out, noun)
	if judge, failed := latestJudge(out.Runs); out.Live != nil && failed && (out.State == nil || !strings.Contains(*out.State, "did not pass")) {
		hits = append(hits, fmt.Sprintf("The recipe is live, but its latest model did not pass its check (%s), and its state line does not say so.", judge))
	}
	if why, failed := newestLearnFailure(out.Runs); out.Live != nil && failed && (out.State == nil || !strings.Contains(*out.State, "failed")) {
		hits = append(hits, fmt.Sprintf("The recipe is live, but its newest learn run failed (%s), and its state line does not say so.", strings.TrimSuffix(why, ".")))
	}
	return append(hits, judgeConditionHits(out)...)
}

var bareUnits = regexp.MustCompile(`\bunits?\b`)

// pageHits collects the page check's hits on one recipe page, each named once.
type pageHits struct {
	noun string
	seen map[string]bool
	hits []string
	// logLinks says the page links the log of a job it ran, so a line may point there for its reason.
	logLinks bool
}

// linksLogs says whether any block of the runs links the log of a job it started.
func linksLogs(runs []gen.RecipeRun) bool {
	for i := range runs {
		for j := range runs[i].Blocks {
			if l := runs[i].Blocks[j].Logs; l != nil && len(*l) > 0 {
				return true
			}
		}
	}
	return false
}

// logsOnly is a line that gives its reason only as a pointer to the logs.
var logsOnly = regexp.MustCompile(`(?i)\b(details|reason|more) (is |are )?in the logs\b|\bsee the logs\b`)

func (p *pageHits) add(h string) {
	if !p.seen[h] {
		p.seen[h] = true
		p.hits = append(p.hits, h)
	}
}

// line checks one line: its raw forms, and "units" where the recipe counts by its own noun.
func (p *pageHits) line(where string, line *string) {
	if line == nil {
		return
	}
	for _, l := range plain.PageLeaks(*line) {
		p.add(fmt.Sprintf("The %s shows a %s, %q.", where, l.Kind, l.Text))
	}
	if logsOnly.MatchString(*line) && !p.logLinks {
		p.add(fmt.Sprintf("The %s sends the reader to the logs for its reason, and the page links no log.", where))
	}
	p.units(where, *line)
}

func (p *pageHits) units(where, line string) {
	if p.noun != "" && p.noun != "units" && bareUnits.MatchString(line) {
		p.add(fmt.Sprintf("The %s says units where this recipe counts %s.", where, p.noun))
	}
}

// block checks one finished block of a run by the page check of finished lines.
func (p *pageHits) block(b *gen.RecipeBlockState) {
	if b.Sentence == nil {
		return
	}
	for _, h := range mr.LineHits(b.Block, b.State, deref64(b.In), deref64(b.Out), *b.Sentence) {
		p.add(h)
	}
	if h := mr.ChipHit(b.Block, mr.Chip(b.State, verdictOf(b)), *b.Sentence); h != "" {
		p.add(h)
	}
	p.units(b.Block+" block's last run", *b.Sentence)
}

// pageLeakHits are the raw forms left in the lines a recipe page shows, each named once: a raw form, a phrase said
// twice, "units" where the recipe counts by its own noun, and on each run's blocks the page check of finished lines.
func pageLeakHits(out *gen.RecipeDetail, noun string) []string {
	p := &pageHits{noun: noun, seen: map[string]bool{}, logLinks: linksLogs(out.Runs)}
	for i := range out.Words {
		p.line(out.Words[i].Block+" block's words", &out.Words[i].Sentence)
	}
	for i := range out.Runs {
		r := &out.Runs[i]
		p.line("failure of a "+r.Flow+" run", r.Error)
		for j := range r.Blocks {
			p.block(&r.Blocks[j])
		}
	}
	p.line("state line", out.State)
	if out.Checks != nil {
		for _, c := range *out.Checks {
			p.units("check line", c)
		}
	}
	return p.hits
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
			return *b.Sentence, b.State == mr.RunFailed || verdictOf(&b) == mr.VerdictFailed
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

func deref64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// verdictOf is the verdict a page shows for a block, or "" when the block has none.
func verdictOf(b *gen.RecipeBlockState) string {
	if b.Verdict == nil {
		return ""
	}
	return string(*b.Verdict)
}
