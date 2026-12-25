package api

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// liveRecipe is one live model pointer a recipe holds: the recipe, its live versions and the model ref a list names it by.
type liveRecipe struct {
	Family, RecipeID, Title, Purpose, Ref string
	Live                                  mr.Live
	Recipe                                mr.Recipe
	// Trained is a recipe with no live model whose flows trained one: Live then names its newest trained model.
	Trained bool
	// Untrained is a live recipe whose flows have trained no model yet, listed so Models counts it as not trained.
	Untrained bool
	// Fold says why the list folds the model away: its recipe is hidden or test work; "" for a listed model.
	Fold string
}

// familyRef is a model's ref with its family, as every family model row is listed, so one pack model learned in two
// families is two rows with two refs.
func familyRef(ref, family string) string {
	if strings.HasPrefix(ref, "recipe:") || strings.Contains(ref, "@") || family == "" {
		return ref
	}
	return ref + "@" + family
}

// recipeModelRef is the ref a recipe's live model is listed by: the pack model it trains when it names one, or the
// recipe itself.
func recipeModelRef(r mr.Recipe) string {
	if t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain)); t.Model != "" {
		return t.Model
	}
	return "recipe:" + r.RecipeID
}

// liveRecipes are the live model pointers of every recipe in the families the reach can read; test and hidden recipes
// and finder recipes are left out, as every list folds them.
func (s *Server) liveRecipes(ctx context.Context, reach access.Reach, rows []portfolio.Row) map[string][]liveRecipe {
	d := s.deps.Recipes
	out := map[string][]liveRecipe{}
	if d.Store == nil || s.deps.Home.Blobs == nil {
		return out
	}
	all := s.listRecipes(ctx, d, s.recipeFamilies(ctx, reach, rows))
	lives := inOrder(len(all), func(i int) *liveRecipe {
		lr, ok := liveOf1(ctx, d, all[i].sum)
		if !ok {
			return nil
		}
		lr.Family, lr.Title = all[i].family, plainTitle(all[i].f, all[i].sum.Title)
		lr.Ref = familyRef(lr.Ref, lr.Family)
		return &lr
	})
	for _, lr := range lives {
		if lr != nil {
			out[lr.Family] = append(out[lr.Family], *lr)
		}
	}
	return out
}

type listedRecipe struct {
	family string
	f      home.Family
	sum    mr.Summary
}

// listRecipes are the recipes of the families, read side by side, each recipe once, in family order.
func (s *Server) listRecipes(ctx context.Context, d RecipeDeps, ids []string) []*listedRecipe {
	lists := inOrder(len(ids), func(i int) []*listedRecipe {
		list, f, err := s.familyRecipes(ctx, d, ids[i])
		if err != nil {
			return nil
		}
		out := make([]*listedRecipe, 0, len(list))
		for k := range list {
			out = append(out, &listedRecipe{ids[i], f, list[k]})
		}
		return out
	})
	seen := map[string]bool{}
	var all []*listedRecipe
	for _, l := range lists {
		for _, x := range l {
			if !seen[x.sum.RecipeID] {
				seen[x.sum.RecipeID] = true
				all = append(all, x)
			}
		}
	}
	return all
}

// recipeFamilies are the families that may hold recipes: the learned families the reach can read, every dataset the
// reach can read, and the families of every row the list already holds, so a live recipe model is listed whichever
// family it learns from, whether or not that family has a learned outcome.
func (s *Server) recipeFamilies(ctx context.Context, reach access.Reach, rows []portfolio.Row) []string {
	ids, err := s.readFamilies(ctx, reach, "list_models")
	if err != nil {
		ids = nil
	}
	if s.deps.Catalog != nil {
		datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
		if err != nil {
			slog.WarnContext(ctx, "the datasets for the Models list could not be read; recipes of families outside the learned index are left out", "error", err)
		}
		for i := range datasets {
			if !slices.Contains(ids, datasets[i].ID) {
				ids = append(ids, datasets[i].ID)
			}
		}
	}
	for i := range rows {
		if f := rows[i].Family; f != "" && !slices.Contains(ids, f) {
			ids = append(ids, f)
		}
	}
	return ids
}

// liveOf1 is the live model pointer of one listed recipe, or false for a test, hidden or finder recipe or one with no
// live model.
func liveOf1(ctx context.Context, d RecipeDeps, sum mr.Summary) (liveRecipe, bool) {
	live, err := d.Store.GetLive(ctx, sum.RecipeID)
	trained, untrained := err != nil || live.Champion.Version == 0, false
	if trained {
		accepted := err == nil
		newest, ok := newestTrained(ctx, d, sum.RecipeID)
		switch {
		case ok:
			live = newest
		case accepted:
			trained, untrained = false, true
		default:
			return liveRecipe{}, false
		}
	}
	v, err := d.Store.GetVersion(ctx, sum.RecipeID, live.RecipeVersion)
	if err != nil {
		return liveRecipe{}, false
	}
	r, err := v.Recipe()
	if _, _, finder := finderOf(r); err != nil || finder {
		return liveRecipe{}, false
	}
	fold := ""
	switch {
	case sum.Hidden:
		fold = "its recipe is hidden"
	case isTestRecipe(sum.RecipeID, sum.Title):
		fold = "its recipe is test work"
	}
	return liveRecipe{RecipeID: sum.RecipeID, Purpose: sum.Purpose, Ref: recipeModelRef(r), Live: live, Recipe: r, Trained: trained, Untrained: untrained, Fold: fold}, true
}

// newestTrained is a pointer to the newest model a recipe's flows trained, for a recipe with no live model.
func newestTrained(ctx context.Context, d RecipeDeps, recipeID string) (mr.Live, bool) {
	models, err := d.Store.Models(ctx, recipeID)
	if err != nil || len(models) == 0 {
		return mr.Live{}, false
	}
	m := slices.MaxFunc(models, func(a, b mr.Model) int { return a.Version - b.Version })
	return mr.Live{RecipeVersion: m.RecipeVersion, Champion: mr.ModelRef{Version: m.Version, Ref: m.Ref, Path: m.Path}}, true
}

// checkModelsSurface is CEAP's own check of the Models list it is about to serve: every live model pointer of a
// recipe must be on it. A recipe whose live model is missing is recorded under its family, where the Quality page
// shows it, and a list that holds it again clears it.
func (s *Server) checkModelsSurface(ctx context.Context, live map[string][]liveRecipe, rows []gen.ModelRow) {
	if s.deps.Recipes.Store == nil {
		return
	}
	for family, hits := range sameTitleHits(rows) {
		hits = append(hits, sameRefHits(rows, family)...)
		s.recordSurfaceCheck(ctx, family, "models-titles", "Models", hits)
	}
	for family, recipes := range live {
		for i := range recipes {
			lr := &recipes[i]
			if err := s.recordModelsRow(ctx, family, lr, rows); err != nil {
				slog.WarnContext(ctx, "models check not recorded", "recipe", lr.RecipeID, "error", err)
			}
		}
	}
}

// recordModelsRow records CEAP's check of one live recipe model on the Models list: missing from it, or shown with a
// raw form in its words; a row that reads well clears the record.
func (s *Server) recordModelsRow(ctx context.Context, family string, lr *liveRecipe, rows []gen.ModelRow) error {
	store, id := s.deps.Recipes.Store, "models-"+lr.RecipeID
	at := slices.IndexFunc(rows, func(m gen.ModelRow) bool { return m.Ref == lr.Ref })
	hits := []string{fmt.Sprintf("the Models list does not show the live model %d of the recipe %q, so its verdict and health are not on any model list.", lr.Live.Champion.Version, lr.Title)}
	if lr.Untrained {
		hits = []string{fmt.Sprintf("the Models list does not show the recipe %q, which is live and has trained no model yet, so Models does not count it as not trained.", lr.Title)}
	}
	if lr.Trained {
		hits = []string{fmt.Sprintf("the Models list does not show model %d, which the flows of the recipe %q trained, so a model its Pipeline names is on no model list.", lr.Live.Champion.Version, lr.Title)}
	}
	if at >= 0 {
		hits = modelRowHits(&rows[at])
	}
	if len(hits) == 0 {
		return store.DeletePageCheck(ctx, family, id)
	}
	return store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: "Models", Hits: hits, At: s.deps.Now().UTC(), Kind: "surface"})
}

// modelRowHits are the raw forms and doubled phrases left in the words one Models row shows.
func modelRowHits(row *gen.ModelRow) []string {
	var hits []string
	for where, line := range map[string]string{"outcome": row.Outcome, "verdict": row.Verdict} {
		for _, l := range plain.PageLeaks(line) {
			hits = append(hits, fmt.Sprintf("The Models row %q shows a %s in its %s, %q.", row.Name, l.Kind, where, l.Text))
		}
	}
	slices.Sort(hits)
	return hits
}

// recipeModelRows are the Models rows of live recipe models that no pack, first-model or program row lists already:
// one source of live models for every list, so a recipe's live model is never left off the portfolio.
func (s *Server) recipeModelRows(ctx context.Context, live map[string][]liveRecipe, listed []portfolio.Row) []portfolio.Row {
	var todo []*liveRecipe
	for _, recipes := range live {
		for i := range recipes {
			lr := &recipes[i]
			taken := func(r portfolio.Row) bool { return r.Ref == lr.Ref }
			if !slices.ContainsFunc(listed, taken) && !slices.ContainsFunc(todo, func(t *liveRecipe) bool { return t.Ref == lr.Ref }) {
				todo = append(todo, lr)
			}
		}
	}
	return inOrder(len(todo), func(i int) portfolio.Row { return s.recipeModelRow(ctx, todo[i]) })
}

func (s *Server) recipeModelRow(ctx context.Context, lr *liveRecipe) portfolio.Row {
	d := s.deps.Recipes
	var runs []gen.RecipeRun
	if stored, err := d.Store.Runs(ctx, lr.RecipeID, 10); err == nil {
		for i := range stored {
			runs = append(runs, recipeRunOf(stored[i], runWordsOf(lr.Recipe, s.unitNoun(ctx, home.Family{ID: lr.Family}, lr.Recipe))))
		}
	}
	verdict := stateWords(lr.Recipe, liveOf(lr.Live), runs, s.modelFactsOf(ctx, d, home.Family{ID: lr.Family}, lr.Recipe, liveOf(lr.Live)))
	if m := s.championMetric(ctx, d, lr.RecipeID, lr.Live.Champion.Version); m != "" {
		verdict = "Live model: " + m + ". " + verdict
	}
	decider := "model"
	if lr.Trained {
		decider = "none"
		verdict = fmt.Sprintf("Not live: its flows trained model version %d and no one has accepted a model of this recipe yet.", lr.Live.Champion.Version)
		if m := s.championMetric(ctx, d, lr.RecipeID, lr.Live.Champion.Version); m != "" {
			verdict += " Its newest model: " + m + "."
		}
	}
	if lr.Untrained {
		decider, verdict = "none", "Not trained yet: "+s.untrainedWhy(ctx, lr, runs)
	}
	health := scoreHealth(runs)
	return portfolio.Row{Ref: lr.Ref, Name: lr.Title, Path: "learned", Family: lr.Family, Version: lr.Live.Champion.Version,
		Outcome: plain.Units(plain.Text(mr.TargetWords(lr.Recipe)), mr.UnitPlural(lr.Recipe.Unit.Kind)), Verdict: verdict, Decider: decider, Health: health,
		AtStake: portfolio.AtStake{Unit: mr.UnitPlural(lr.Recipe.Unit.Kind), Text: "not counted for a recipe yet"},
		Link:    "/data/" + lr.Family + "/recipes/" + lr.RecipeID}
}

// untrainedWhy says why a live recipe has no model: its newest learn run's own reason, else what its model facts say.
func (s *Server) untrainedWhy(ctx context.Context, lr *liveRecipe, runs []gen.RecipeRun) string {
	if why, failed := newestLearnFailure(runs); failed {
		return "its newest learn run failed: " + why
	}
	f, _, err := s.loadFamily(ctx, lr.Family)
	if err != nil {
		f = home.Family{ID: lr.Family}
	}
	return reasonWords(s.modelFactsOf(ctx, s.deps.Recipes, f, lr.Recipe, liveOf(lr.Live)).noModelWhy()) + "."
}

// scoreHealth is a recipe model's health line from its runs, newest first: the newest passed monitor line, else why the
// newest score run failed, else that no score run has checked it yet.
func scoreHealth(runs []gen.RecipeRun) portfolio.Health {
	if line, ok := monitorLine(runs); ok {
		return portfolio.Health{State: "healthy", Reason: line}
	}
	for i := range runs {
		r := &runs[i]
		if r.Flow != mr.FlowScore {
			continue
		}
		if r.State == mr.RunFailed {
			why := strings.TrimSuffix(plain.Text(derefText(r.Error)), ".")
			if why == "" {
				why = "it recorded no reason"
			}
			return portfolio.Health{State: "not_monitored", Reason: "Not checked on new data: the last score run failed, " + lowerFirst(why) + "."}
		}
		break
	}
	return portfolio.Health{State: "not_monitored", Reason: "No score run has checked this model on new data yet."}
}

// monitorLine is the newest passed monitor line of a recipe's score runs.
func monitorLine(runs []gen.RecipeRun) (string, bool) {
	for i := range runs {
		for j := range runs[i].Blocks {
			b := &runs[i].Blocks[j]
			if b.Block == mr.BlockMonitor && b.State == mr.RunPassed && b.Sentence != nil && *b.Sentence != "" {
				return *b.Sentence, true
			}
		}
	}
	return "", false
}

// sameTitleHits are the Models rows of one family that share a title with nothing that tells them apart, by family:
// a reader cannot tell which row is which model. A family whose rows all read apart gets an empty list, so its
// earlier record clears.
func sameTitleHits(rows []gen.ModelRow) map[string][]string {
	count := map[[2]string]int{}
	out := map[string][]string{}
	for i := range rows {
		f := derefText(rows[i].Family)
		if f == "" {
			continue
		}
		count[[2]string{f, rows[i].Name}]++
		out[f] = nil
	}
	keys := slices.SortedFunc(maps.Keys(count), func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) })
	for _, k := range keys {
		if n := count[k]; n > 1 {
			out[k[0]] = append(out[k[0]], fmt.Sprintf("The Models list shows %d rows titled %q with nothing that tells them apart.", n, k[1]))
		}
	}
	return out
}

// nameApart makes the Models rows of one family that share a title read apart, for any family: each says what kind of
// model it is and which version, and rows still alike say which of the rows with that title they are, as the recipe
// list marks recipes with the same title.
func nameApart(rows []gen.ModelRow) []gen.ModelRow {
	groups := map[[2]string][]int{}
	for i := range rows {
		k := [2]string{derefText(rows[i].Family), rows[i].Name}
		groups[k] = append(groups[k], i)
	}
	for k, idx := range groups {
		if len(idx) > 1 && k[0] != "" {
			nameGroup(rows, k[1], idx)
		}
	}
	return rows
}

// nameGroup names apart the rows of one family that share a title.
func nameGroup(rows []gen.ModelRow, title string, idx []int) {
	labels := map[string][]int{}
	for _, i := range idx {
		l := rowKind(&rows[i])
		labels[l] = append(labels[l], i)
	}
	for l, same := range labels {
		for n, i := range same {
			rows[i].Name = title + " (" + l + ")"
			if len(same) > 1 {
				rows[i].Name = fmt.Sprintf("%s (%s; %d of %d with this title)", title, l, n+1, len(same))
			}
		}
	}
}

// rowKind says what kind of model a Models row is, with its version when it has one.
func rowKind(r *gen.ModelRow) string {
	kind := "recipe"
	switch {
	case r.Path == portfolio.PathProgram:
		kind = "program"
	case !strings.HasPrefix(r.Ref, "recipe:") && strings.Contains(r.Ref, "@"):
		kind = "first model"
	}
	if r.Version != nil && *r.Version > 0 {
		return fmt.Sprintf("%s, model %d", kind, *r.Version)
	}
	return kind
}

// sameRefHits are the Models rows of a family that share one ref with another row, which a page then shows as one row
// twice.
func sameRefHits(rows []gen.ModelRow, family string) []string {
	count := map[string]int{}
	for i := range rows {
		count[rows[i].Ref]++
	}
	var hits []string
	for _, ref := range slices.Sorted(maps.Keys(count)) {
		in := slices.IndexFunc(rows, func(r gen.ModelRow) bool { return r.Ref == ref && derefText(r.Family) == family })
		if count[ref] > 1 && in >= 0 {
			hits = append(hits, fmt.Sprintf("The Models list gives %d rows the one id %q, so the page shows one of them %d times.", count[ref], ref, count[ref]))
		}
	}
	return hits
}
