package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type RecipeFlows interface {
	StartFlow(ctx context.Context, in mr.FlowInput) error
}

type RecipeOutputs interface {
	ReadOutput(ctx context.Context, key string) ([]byte, error)
}

type PairStep interface {
	MakePairs(ctx context.Context, r mr.Recipe, recipeVersion int) error
}

type RecipeDeps struct {
	Store   *mr.Store
	Flows   RecipeFlows
	Outputs RecipeOutputs
	Pairs   PairStep
	Lists   *recipelists.Store
	Events  RecipeEvents
}

var ErrRecipesOff = errors.New("model recipes are not wired on this stage")

func mapRecipeError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, ErrRecipesOff):
		body.Code = "not_implemented"
		return http.StatusNotImplemented, body, true
	case errors.Is(err, mr.ErrNotFound):
		body.Code = "not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, mr.ErrBadMove):
		body.Code = "bad_move"
		return http.StatusBadRequest, body, true
	case errors.Is(err, mr.ErrMoved), errors.Is(err, mr.ErrExists), errors.Is(err, mr.ErrNotParked), errors.Is(err, mr.ErrPointer),
		errors.Is(err, mr.ErrExpired), errors.Is(err, mr.ErrNotLive), errors.Is(err, ErrNoPairs):
		body.Code = "conflict"
		return http.StatusConflict, body, true
	}
	return 0, body, false
}

func (s *Server) recipes() (RecipeDeps, error) {
	d := s.deps.Recipes
	if d.Store == nil || d.Flows == nil {
		return d, ErrRecipesOff
	}
	if d.Pairs == nil {
		d.Pairs = familyPairs{s: s, store: d.Store}
	}
	return d, nil
}

func (s *Server) ListRecipes(ctx context.Context, req gen.ListRecipesRequestObject) (gen.ListRecipesResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	list, f, err := s.familyRecipes(ctx, d, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.RecipeList{Recipes: []gen.RecipeSummary{}}
	kept := sameTitleKept(ctx, d, f, list)
	var hits []string
	for _, r := range list {
		row := gen.RecipeSummary{RecipeId: r.RecipeID, Title: plainTitle(f, r.Title), Purpose: r.Purpose}
		test := isTestRecipe(r.RecipeID, r.Title)
		if test {
			row.Test = &test
		}
		if live, err := d.Store.GetLive(ctx, r.RecipeID); err == nil {
			row.Live = liveOf(live)
		}
		hits = append(hits, listHits(row.Title, test, s.fillSummary(ctx, d, f, &row))...)
		markHidden(ctx, d, r, &row)
		s.fillChecks(ctx, d, f, &row)
		if id, ok := kept[r.RecipeID]; ok && row.Hidden == nil {
			hidden, why := true, "Same title and purpose as a recipe CEAP keeps listed. Hide that one to list this one instead."
			row.DuplicateOf, row.Hidden, row.HiddenWhy = &id, &hidden, &why
		}
		out.Recipes = append(out.Recipes, row)
	}
	hits = append(hits, listedTwinHits(out.Recipes)...)
	s.recordSurfaceCheck(ctx, req.Id, "recipe-list", "Recipes list", hits)
	return gen.ListRecipes200JSONResponse(out), nil
}

// listedTwinHits are CEAP's own check that one purpose reads once on the list: two listed recipes that share a title
// and a purpose are a hit, whatever the family.
func listedTwinHits(rows []gen.RecipeSummary) []string {
	seen := map[string]int{}
	var order []string
	for i := range rows {
		r := &rows[i]
		if r.Hidden != nil && *r.Hidden || r.Test != nil && *r.Test {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(r.Title)) + "#" + r.Purpose
		if seen[k] == 0 {
			order = append(order, k)
		}
		seen[k]++
	}
	var hits []string
	for _, k := range order {
		if n := seen[k]; n > 1 {
			hits = append(hits, fmt.Sprintf("The recipe list shows %d recipes titled %q with one purpose; one should be listed and the others folded away.", n, strings.SplitN(k, "#", 2)[0]))
		}
	}
	return hits
}

// listHits are the recipe list check's hits on one row, by its title; test work is left out, as the list folds it.
func listHits(title string, test bool, hits []string) []string {
	if test {
		return nil
	}
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, "Recipe "+title+": "+h)
	}
	return out
}

// markHidden folds a recipe away when a person hid it, or when its outcome needs a table this family does not have,
// as a migrated outcome of another family does.
func markHidden(ctx context.Context, d RecipeDeps, r mr.Summary, row *gen.RecipeSummary) {
	why := "You hid it."
	if !r.Hidden {
		why = missingData(ctx, d, r.RecipeID)
	}
	if why != "" {
		hidden := true
		row.Hidden, row.HiddenWhy = &hidden, &why
	}
}

func (s *Server) fillChecks(ctx context.Context, d RecipeDeps, f home.Family, row *gen.RecipeSummary) {
	if checks := s.recipeChecks(ctx, d, f, row.RecipeId); len(checks) > 0 {
		row.Checks = &checks
	}
}

// recipeChecks is CEAP's own fit check of a recipe's newest version, in words: what keeps it from working as its title
// says, and the places and times its title names that no rule keeps to.
func (s *Server) recipeChecks(ctx context.Context, d RecipeDeps, f home.Family, recipeID string) []string {
	versions, err := d.Store.Versions(ctx, recipeID)
	if err != nil || len(versions) == 0 {
		return nil
	}
	r, err := versions[len(versions)-1].Recipe()
	if err != nil {
		return nil
	}
	runs := runRefusals(s.runProblems(ctx, r, f, false))
	r.Title = plainTitle(f, r.Title)
	return append(runs, nounWords(mr.FitWords(mr.Fit(r, factsOf(f))), s.unitNoun(ctx, f, r))...)
}

// runRefusals words the run checks a stored recipe fails: its next run is refused before any spend, for this reason.
func runRefusals(problems []mr.Problem) []string {
	out := make([]string, 0, len(problems))
	for _, p := range problems {
		out = append(out, "Its next run would be refused: "+p.Reason+".")
	}
	return out
}

// missingData says the table a recipe's outcome needs and its family lacks, or "" when it has all it needs.
func missingData(ctx context.Context, d RecipeDeps, recipeID string) string {
	v, err := d.Store.GetVersion(ctx, recipeID, 1)
	if err != nil {
		return ""
	}
	rec, err := v.Recipe()
	if err != nil {
		return ""
	}
	if t, _ := mr.Settings[mr.TargetSettings](rec.Block(mr.BlockTarget)); t.PlanOutcome != nil && t.PlanOutcome.Missing != "" {
		return "It needs " + t.PlanOutcome.Missing + ", which this data does not have."
	}
	return ""
}

func (s *Server) HideRecipe(ctx context.Context, req gen.HideRecipeRequestObject) (gen.HideRecipeResponseObject, error) {
	d, err := s.recipes()
	if err != nil || req.Body == nil {
		return nil, errors.Join(err, &dataset.FieldError{Field: "hidden", Reason: "say whether to hide the recipe"})
	}
	v, err := d.Store.GetVersion(ctx, req.Rid, 1)
	if err != nil {
		return nil, err
	}
	r, err := v.Recipe()
	if err != nil {
		return nil, err
	}
	if !inFamily(s.recipeFamily(ctx, req.Id), r.Family) {
		return nil, fmt.Errorf("recipe %s in %s: %w", req.Rid, req.Id, mr.ErrNotFound)
	}
	if err := d.Store.SetHidden(ctx, r.Family, req.Rid, req.Body.Hidden); err != nil {
		return nil, err
	}
	return gen.HideRecipe200JSONResponse{Hidden: req.Body.Hidden}, nil
}

// isTestRecipe is the recipe list's test flag; the brief leaves the same test work out with the same rule.
func isTestRecipe(id, title string) bool {
	return writeup.TestWork(id, title)
}

func liveOf(l mr.Live) *gen.RecipeLive {
	return &gen.RecipeLive{RecipeVersion: l.RecipeVersion, ModelVersion: l.Champion.Version, AcceptedBy: l.AcceptedBy, AcceptedAt: l.AcceptedAt}
}

func (s *Server) CreateRecipe(ctx context.Context, req gen.CreateRecipeRequestObject) (gen.CreateRecipeResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Recipe == nil {
		if req.Body != nil && req.Body.Prompt != nil {
			return s.createFromPrompt(ctx, d, req.Id, *req.Body.Prompt)
		}
		return nil, &dataset.FieldError{Field: "recipe", Reason: "send the recipe JSON or a prompt"}
	}
	r, problems, err := s.checkRecipe(ctx, req.Id, *req.Body.Recipe)
	if err != nil || len(problems) > 0 {
		return gen.CreateRecipe200JSONResponse(savedOf(r, 0, problems)), err
	}
	if err := d.Store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: s.deps.Actor(ctx), MadeHow: "person"}); err != nil {
		return nil, err
	}
	if err := storeBlocks(ctx, d, r); err != nil {
		return nil, err
	}
	return gen.CreateRecipe200JSONResponse(savedOf(r, 1, nil)), nil
}

func (s *Server) checkRecipe(ctx context.Context, family string, raw map[string]any) (mr.Recipe, []mr.Problem, error) {
	body, err := json.Marshal(raw)
	if err != nil {
		return mr.Recipe{}, nil, err
	}
	r, err := mr.Parse(body)
	if err != nil {
		return r, []mr.Problem{{Field: "recipe", Reason: err.Error()}}, nil
	}
	if r.Family == "" {
		r.Family = family
	}
	if r.Family != family {
		return r, []mr.Problem{{Field: "family", Reason: fmt.Sprintf("the recipe names family %s, not %s", r.Family, family)}}, nil
	}
	r = mr.WithDefaultSchedules(r)
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return r, nil, err
	}
	problems := mr.Check(r, factsOf(f))
	r, ready := s.saveReady(ctx, r, f)
	apps, err := s.endpointProblems(ctx, r)
	return r, mergeProblems(problems, ready, apps), err
}

// saveReady is what a save adds to the save rules, on every path that saves a recipe: an event label keeps the family's
// plan, and the recipe passes every check its runs make.
func (s *Server) saveReady(ctx context.Context, r mr.Recipe, f home.Family) (mr.Recipe, []mr.Problem) {
	var problems []mr.Problem
	if r.Purpose == mr.PurposeClassify {
		r, problems = compileProblems(r, f)
	}
	return r, mergeProblems(problems, s.runProblems(ctx, r, f, true))
}

// namesAColumn says whether the column checks already named a column problem, which the spec check's own column
// check would repeat in other words; the spec check's other checks still run.
func namesAColumn(problems []mr.Problem) bool {
	return slices.ContainsFunc(problems, func(p mr.Problem) bool { return strings.HasPrefix(p.Reason, "column ") })
}

// mergeProblems is every problem of every check kind in one answer, each once: no kind waits for another to pass.
func mergeProblems(lists ...[]mr.Problem) []mr.Problem {
	var out []mr.Problem
	seen := map[mr.Problem]bool{}
	for _, list := range lists {
		for _, p := range list {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// compileProblems compiles an event label with the family's own plan, and keeps that plan, at its tables' current
// versions, in the recipe's data block
// so the run, which has no family at hand, compiles it the same way.
func compileProblems(r mr.Recipe, f home.Family) (mr.Recipe, []mr.Problem) {
	t, err := mr.Settings[mr.TargetSettings](r.Block(mr.BlockTarget))
	if err != nil || t.Label == mr.LabelColumn {
		return r, nil
	}
	plan := brain.PlanOutcomes(f)
	if _, err := mr.CompilePlan(r, &plan); err != nil && t.PlanOutcome == nil {
		return r, []mr.Problem{{Field: "blocks.target", Reason: err.Error()}}
	}
	kept, err := mr.WithPlan(r, plan)
	if err != nil {
		return r, []mr.Problem{{Field: "blocks.data", Reason: err.Error()}}
	}
	return kept, nil
}

// runProblems is every check a run makes on the recipe's shape and on its data's columns, read before the run: the
// chain check of each block version (saving says whether the blocks this save stores count as stored), the compile, and
// a column outcome's columns in its table.
func (s *Server) runProblems(ctx context.Context, r mr.Recipe, f home.Family, saving bool) []mr.Problem {
	d, err := s.recipes()
	if err != nil {
		return []mr.Problem{{Field: "recipe", Reason: err.Error()}}
	}
	stored, err := d.Store.StoredContracts(ctx, r.RecipeID)
	if err != nil {
		return []mr.Problem{{Field: "recipe", Reason: "its stored block versions cannot be read: " + err.Error()}}
	}
	if saving {
		stored = mr.SavedContracts(r, stored)
	}
	problems := slices.Concat(mr.ColumnProblems(r, columnTypes(f)), mr.RunProblems(r, stored), mr.PinProblems(r, s.currentVersions(ctx)),
		mr.ProfileProblems(r, personalProfiles(f)))
	if reason := specProblem(r, f); reason != "" && (!strings.HasPrefix(reason, "column ") || !namesAColumn(problems)) {
		problems = append(problems, mr.Problem{Field: "blocks.target", Reason: reason})
	}
	return problems
}

// specProblem is the column outcome's spec check against its table: columns, conditions and the time column, or "".
func specProblem(r mr.Recipe, f home.Family) string {
	if r.Purpose != mr.PurposeClassify {
		return ""
	}
	c, err := mr.Compile(r)
	if err != nil || c.Brain == nil {
		return ""
	}
	table := c.Brain.Label.Table
	if table == "" {
		table = r.Table
	}
	return c.Brain.Check(f.Table(table), 0)
}

// columnTypes answers a column's type from the family's profile, for the save's column checks.
func columnTypes(f home.Family) mr.ColumnTypes {
	return func(table, column string) (string, bool) {
		t := f.Table(table)
		if t.Dataset == "" {
			return "", false
		}
		if column == "" {
			return "", true
		}
		c, ok := t.Column(column)
		return c.Type, ok
	}
}

// currentVersions answers each table's current data version from the dataset store, the record the run's data block
// reads too.
func (s *Server) currentVersions(ctx context.Context) mr.CurrentVersion {
	if s.deps.Datasets == nil {
		return nil
	}
	return func(table string) (int, error) {
		v, err := s.deps.Datasets.GetLatestDataset(ctx, table)
		if errors.Is(err, dataset.ErrNotFound) {
			return 0, fmt.Errorf("%s: %w", table, mr.ErrNotFound)
		}
		return v.Version, err
	}
}

// storeBlocks stores each block version a saved recipe names that CEAP does not own, so its runs' chain check finds them.
func storeBlocks(ctx context.Context, d RecipeDeps, r mr.Recipe) error {
	for _, b := range mr.StoredBlocks(r) {
		if err := d.Store.PutBlock(ctx, r.RecipeID, b); err != nil && !errors.Is(err, mr.ErrExists) {
			return err
		}
	}
	return nil
}

func savedOf(r mr.Recipe, version int, problems []mr.Problem) gen.RecipeSaved {
	out := gen.RecipeSaved{Saved: version > 0, Problems: []gen.RecipeProblem{}}
	for _, p := range problems {
		out.Problems = append(out.Problems, gen.RecipeProblem{Field: p.Field, Reason: plain.Scrub(p.Reason)})
	}
	if version == 0 {
		return out
	}
	recipe := gen.ModelRecipeJson(recipeJSON(r))
	words := wordsOf(r, "")
	out.RecipeId, out.Version, out.Recipe, out.Words = &r.RecipeID, &version, &recipe, &words
	return out
}

func recipeJSON(r mr.Recipe) map[string]any {
	raw, _ := r.Encode()
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

// nameTable says the data block's table by the family's name, so "It reads nyc_yellow" reads "It reads your NYC
// yellow data".
func nameTable(words []gen.RecipeSentence, table, name string) {
	if name == "" || table == "" {
		return
	}
	for i := range words {
		if words[i].Block == mr.BlockData {
			words[i].Sentence = strings.Replace(words[i].Sentence, " "+plain.Text(table), " your "+name+" data", 1)
		}
	}
}

// nounWords says each line by the recipe's own noun for what it picks.
func nounWords(lines []string, noun string) []string {
	for i := range lines {
		lines[i] = plain.Units(lines[i], noun)
	}
	return lines
}

func wordsOf(r mr.Recipe, noun string) []gen.RecipeSentence {
	out := []gen.RecipeSentence{}
	for _, w := range mr.Words(r) {
		source := mr.SourceWords(r.Block(w.Block).Source)
		if source == "" {
			source = mr.SourceWords(mr.SourceDefault)
		}
		out = append(out, gen.RecipeSentence{Block: w.Block, Sentence: plain.Units(plain.Text(w.Sentence), cmp.Or(noun, mr.UnitPlural(r.Unit.Kind))), Source: &source})
	}
	return out
}

func (s *Server) GetRecipe(ctx context.Context, req gen.GetRecipeRequestObject) (gen.GetRecipeResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	versions, err := d.Store.Versions(ctx, req.Rid)
	if err != nil || len(versions) == 0 {
		return nil, errors.Join(err, fmt.Errorf("recipe %s: %w", req.Rid, mr.ErrNotFound))
	}
	shown := versions[len(versions)-1]
	out := gen.RecipeDetail{Versions: []gen.RecipeVersionInfo{}, Moves: []gen.RecipeMove{}, Runs: []gen.RecipeRun{}}
	if live, err := d.Store.GetLive(ctx, req.Rid); err == nil {
		out.Live = liveOf(live)
		shown = versions[max(0, min(len(versions), live.RecipeVersion)-1)]
	}
	r, err := shown.Recipe()
	if err != nil {
		return nil, err
	}
	f := s.recipeFamily(ctx, req.Id)
	if !inFamily(f, r.Family) {
		return nil, fmt.Errorf("recipe %s in %s: %w", req.Rid, req.Id, mr.ErrNotFound)
	}
	noun := s.unitNoun(ctx, f, r)
	out.Recipe, out.Version, out.Words = recipeJSON(r), shown.Version, wordsOf(r, noun)
	out.InputKinds = inputKindsOf(r)
	nameTable(out.Words, r.Table, f.Name)
	out.Recipe["title"] = plainTitle(f, r.Title)
	for _, v := range versions {
		out.Versions = append(out.Versions, versionInfo(v))
	}
	if err := s.fillHistory(ctx, d, req.Rid, &out, runWordsOf(r, noun)); err != nil {
		return nil, err
	}
	if err := s.finishRecipe(ctx, f, r, shown.Version, &out); err != nil {
		return nil, err
	}
	return gen.GetRecipe200JSONResponse(out), nil
}

// finishRecipe adds a recipe page's finder runs and CEAP's own checks of it: what keeps the recipe from working as its
// title says, and the page check of the lines the page shows.
func (s *Server) finishRecipe(ctx context.Context, f home.Family, r mr.Recipe, version int, out *gen.RecipeDetail) error {
	shown := r
	shown.Title = plainTitle(f, r.Title)
	noun := s.unitNoun(ctx, f, r)
	checks := runRefusals(s.runProblems(ctx, r, f, false))
	checks = append(checks, nounWords(mr.FitWords(mr.Fit(shown, factsOf(f))), noun)...)
	if len(checks) > 0 {
		out.Checks = &checks
	}
	if !slices.ContainsFunc(out.Runs, func(run gen.RecipeRun) bool { return run.Flow == mr.FlowTrain }) {
		finder, err := s.readFinderRuns(ctx, f, r, version)
		if err != nil {
			return err
		}
		out.Runs = append(out.Runs, finder...)
	}
	facts := s.modelFactsOf(ctx, s.deps.Recipes, f, r, out.Live)
	state := stateWords(r, out.Live, out.Runs, facts)
	out.State = &state
	s.checkRecipePage(ctx, r.Family, plainTitle(f, r.Title), out, runWordsOf(r, noun), facts, noun)
	return nil
}

// recipeFamily is the family a recipe page is read under; a family that cannot be read is the id alone.
func (s *Server) recipeFamily(ctx context.Context, id string) home.Family {
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return home.Family{ID: id}
	}
	return f
}

func versionInfo(v mr.Version) gen.RecipeVersionInfo {
	info := gen.RecipeVersionInfo{Version: v.Version, MadeBy: v.MadeBy, MadeHow: v.MadeHow, At: v.At}
	if v.From > 0 {
		info.From = &v.From
	}
	if vr, err := v.Recipe(); err == nil {
		body, words := gen.ModelRecipeJson(recipeJSON(vr)), wordsOf(vr, "")
		info.Recipe, info.Words = &body, &words
	}
	return info
}

func (s *Server) fillHistory(ctx context.Context, d RecipeDeps, recipeID string, out *gen.RecipeDetail, words runWords) error {
	moves, err := d.Store.Moves(ctx, recipeID, 20)
	if err != nil {
		return err
	}
	for i := range moves {
		out.Moves = append(out.Moves, moveOf(moves[i]))
	}
	runs, err := d.Store.Runs(ctx, recipeID, 10)
	if err != nil {
		return err
	}
	for i := range runs {
		row := recipeRunOf(runs[i], words)
		if runs[i].Flow == mr.FlowTrain {
			s.readJudge(ctx, d, &runs[i], &row, words.classify)
		}
		out.Runs = append(out.Runs, row)
	}
	return nil
}

func moveOf(m mr.MoveRecord) gen.RecipeMove {
	out := gen.RecipeMove{Kind: gen.RecipeMoveKind(m.Kind), To: gen.RecipePointer{RecipeVersion: m.To.RecipeVersion, ModelVersion: m.To.ModelVersion}, By: m.By, At: m.At}
	if m.From != nil {
		out.From = &gen.RecipePointer{RecipeVersion: m.From.RecipeVersion, ModelVersion: m.From.ModelVersion}
	}
	if m.Reason != "" {
		out.Reason = &m.Reason
	}
	return out
}

// recipeRunOf is one run as a recipe page shows it: every line through the shared wording layer, failures too, and
// counts of units named by the recipe's own noun, so runs written before a wording rule read by it.
func recipeRunOf(r mr.Run, w runWords) gen.RecipeRun {
	units := w.units
	out := gen.RecipeRun{Flow: r.Flow, RunId: r.RunID, State: r.State, RecipeVersion: r.Input.RecipeVersion, Mode: r.Input.Mode, Blocks: []gen.RecipeBlockState{}, StartedAt: &r.StartedAt, EndedAt: r.EndedAt}
	mv := r.Input.ModelVersion
	out.ModelVersion = &mv
	if r.WaitingBlock != "" {
		out.WaitingBlock, out.WaitExpires = &r.WaitingBlock, r.WaitExpires
	}
	if r.Error != "" {
		words := plain.Units(plain.Failure(r.Error), units)
		out.Error = &words
	}
	for _, b := range mr.FlowBlocks(r.Flow, r.Input.Mode) {
		st, ok := r.Blocks[b]
		if !ok {
			continue
		}
		cost := float32(st.CostUSD)
		state, sentence := mr.Shown(st, units)
		row := gen.RecipeBlockState{Block: b, State: state, CostUsd: &cost, In: &st.In, Out: &st.Out, Rejected: &st.Rejected, Sentence: &sentence, Seconds: someSeconds(st.Seconds)}
		if logs := st.RanOf().Logs; len(logs) > 0 {
			links := make([]gen.RecipeLogLink, 0, len(logs))
			for _, l := range logs {
				links = append(links, gen.RecipeLogLink{Label: l.Label, Url: l.URL})
			}
			row.Logs = &links
		}
		if v := cmpVerdict(st.Verdict, b, sentence, w.wantHigh); v != "" {
			verdict := gen.RecipeBlockStateVerdict(v)
			row.Verdict = &verdict
		}
		out.Blocks = append(out.Blocks, row)
	}
	return out
}

func (s *Server) ProposeRecipeBlock(ctx context.Context, req gen.ProposeRecipeBlockRequestObject) (gen.ProposeRecipeBlockResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "proposal", Reason: "send the block settings, an app or a prompt"}
	}
	if req.Body.Prompt != nil {
		return s.proposeFromPrompt(ctx, d, req)
	}
	base, n, err := s.latestRecipe(ctx, d, req.Rid)
	if err != nil {
		return nil, err
	}
	r, block, err := proposed(base, string(req.Block), *req.Body)
	if err != nil {
		return nil, err
	}
	raw := recipeJSON(r)
	checked, problems, err := s.checkRecipe(ctx, req.Id, raw)
	if err != nil || len(problems) > 0 {
		return gen.ProposeRecipeBlock200JSONResponse(savedOf(checked, 0, problems)), err
	}
	c, _ := mr.ContractOf(string(req.Block))
	body, _ := json.Marshal(block)
	if err := d.Store.PutBlock(ctx, r.RecipeID, mr.BlockVersion{Block: string(req.Block), Version: block.Version, Body: string(body), Contract: c.Contract}); err != nil && !errors.Is(err, mr.ErrExists) {
		return nil, err
	}
	if err := storeBlocks(ctx, d, checked); err != nil {
		return nil, err
	}
	how := "person"
	if block.Source == mr.SourceCode {
		how = "app"
	}
	if err := d.Store.PutVersion(ctx, checked, mr.Version{Version: n + 1, MadeBy: s.deps.Actor(ctx), MadeHow: how, From: n}); err != nil {
		return nil, err
	}
	return gen.ProposeRecipeBlock200JSONResponse(savedOf(checked, n+1, nil)), nil
}

func (s *Server) latestRecipe(ctx context.Context, d RecipeDeps, recipeID string) (mr.Recipe, int, error) {
	n, err := d.Store.NextVersion(ctx, recipeID)
	if err != nil {
		return mr.Recipe{}, 0, err
	}
	v, err := d.Store.GetVersion(ctx, recipeID, n-1)
	if err != nil {
		return mr.Recipe{}, 0, err
	}
	r, err := v.Recipe()
	return r, n - 1, err
}

func proposed(base mr.Recipe, name string, p gen.RecipeBlockProposal) (mr.Recipe, mr.Block, error) {
	r := base
	r.Blocks = map[string]mr.Block{}
	for k, v := range base.Blocks {
		r.Blocks[k] = v
	}
	old := base.Blocks[name]
	b := mr.Block{Source: mr.SourceDefault, Version: max(old.Version, 1) + 1}
	if p.Source != nil {
		b.Source = string(*p.Source)
	}
	if p.Settings != nil {
		raw, err := json.Marshal(*p.Settings)
		if err != nil {
			return r, b, err
		}
		b.Settings = raw
	}
	if p.App != nil {
		b.App = &mr.AppRef{App: p.App.App, SHA256: p.App.Sha256}
	}
	r.Blocks[name] = b
	return r, b, nil
}

// versionExists refuses, before anything starts or moves, a request that names a recipe version the recipe does not
// have, with a 400 that names it.
func versionExists(ctx context.Context, d RecipeDeps, recipeID string, version int) error {
	_, err := d.Store.GetVersion(ctx, recipeID, version)
	if errors.Is(err, mr.ErrNotFound) {
		if _, first := d.Store.GetVersion(ctx, recipeID, 1); errors.Is(first, mr.ErrNotFound) {
			return fmt.Errorf("recipe %s: %w", recipeID, mr.ErrNotFound)
		}
		return &dataset.FieldError{Field: "recipeVersion", Reason: fmt.Sprintf("recipe %s has no version %d", recipeID, version)}
	}
	return err
}

func (s *Server) startRun(ctx context.Context, d RecipeDeps, in mr.FlowInput) (gen.RecipeRunStarted, error) {
	if in.RunID == "" {
		in.RunID = "r-" + s.deps.NewID()
	}
	if in.Trigger == "" {
		in.Trigger = mr.TriggerManual
	}
	if err := d.Flows.StartFlow(ctx, in); err != nil {
		return gen.RecipeRunStarted{}, err
	}
	out := gen.RecipeRunStarted{RunId: in.RunID, Flow: in.Flow, RecipeVersion: in.RecipeVersion}
	if in.Resume != nil {
		out.Resumes = &in.Resume.RunID
	}
	return out, nil
}

func (s *Server) StartRecipeExperiment(ctx context.Context, req gen.StartRecipeExperimentRequestObject) (gen.StartRecipeExperimentResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "recipeVersion", Reason: "name the proposed version"}
	}
	if err := versionExists(ctx, d, req.Rid, req.Body.RecipeVersion); err != nil {
		return nil, err
	}
	out, err := s.startRun(ctx, d, mr.FlowInput{RecipeID: req.Rid, Flow: mr.FlowExperiment, RecipeVersion: req.Body.RecipeVersion, Mode: mr.ModeRun})
	if err != nil {
		return nil, err
	}
	return gen.StartRecipeExperiment200JSONResponse(out), nil
}

func (s *Server) StartRecipeRun(ctx context.Context, req gen.StartRecipeRunRequestObject) (gen.StartRecipeRunResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "flow", Reason: "name the flow"}
	}
	in := mr.FlowInput{RecipeID: req.Rid, Flow: string(req.Body.Flow), Mode: mr.ModeRun}
	if req.Body.Mode != nil {
		in.Mode = string(*req.Body.Mode)
	}
	if req.Body.Block != nil {
		in.Block = *req.Body.Block
	}
	if req.Body.Origin != nil {
		in.Origin = req.Body.Origin.String()
	}
	live, liveErr := d.Store.GetLive(ctx, req.Rid)
	in.RecipeVersion, in.ModelVersion = live.RecipeVersion, live.Champion.Version
	if req.Body.RecipeVersion != nil {
		in.RecipeVersion = *req.Body.RecipeVersion
	}
	if in.Flow == mr.FlowScore && (liveErr != nil || in.RecipeVersion != live.RecipeVersion) {
		return nil, fmt.Errorf("%w: version %d", mr.ErrNotLive, in.RecipeVersion)
	}
	if in.RecipeVersion == 0 {
		return nil, &dataset.FieldError{Field: "recipeVersion", Reason: "the recipe has no live version; name the version to train"}
	}
	if err := versionExists(ctx, d, req.Rid, in.RecipeVersion); err != nil {
		return nil, err
	}
	out, err := s.startRun(ctx, d, in)
	if err != nil {
		return nil, err
	}
	return gen.StartRecipeRun200JSONResponse(out), nil
}

func (s *Server) AcceptRecipe(ctx context.Context, req gen.AcceptRecipeRequestObject) (gen.AcceptRecipeResponseObject, error) {
	d, err := s.recipes()
	if err != nil || req.Body == nil {
		return nil, errors.Join(err, &dataset.FieldError{Field: "body", Reason: "name a version or a run"})
	}
	if req.Body.RunId != nil {
		parked, err := d.Store.GetRun(ctx, req.Rid, mr.FlowTrain, *req.Body.RunId)
		if err != nil {
			return nil, err
		}
		return s.acceptTrained(ctx, d, req.Rid, parked)
	}
	if req.Body.RecipeVersion == nil {
		return nil, &dataset.FieldError{Field: "recipeVersion", Reason: "name the version to accept"}
	}
	if err := versionExists(ctx, d, req.Rid, *req.Body.RecipeVersion); err != nil {
		return nil, err
	}
	live, _ := d.Store.GetLive(ctx, req.Rid)
	to := mr.Pointer{RecipeVersion: *req.Body.RecipeVersion, ModelVersion: live.Champion.Version}
	if req.Body.ModelVersion != nil {
		to.ModelVersion = *req.Body.ModelVersion
	}
	if err := s.checkSwapJudged(ctx, d, req.Rid, *req.Body.RecipeVersion, live); err != nil {
		return nil, err
	}
	if req.Body.ModelVersion == nil {
		parked, ok, err := waitingTrain(ctx, d, req.Rid, *req.Body.RecipeVersion)
		if err != nil {
			return nil, err
		}
		if ok {
			return s.acceptTrained(ctx, d, req.Rid, parked)
		}
	}
	move, err := s.move(ctx, d, req.Rid, mr.MoveAccept, to, "accepted on the recipe page")
	if err != nil {
		return nil, err
	}
	return gen.AcceptRecipe200JSONResponse{Move: move}, nil
}

func (s *Server) move(ctx context.Context, d RecipeDeps, recipeID, kind string, to mr.Pointer, reason string) (*gen.RecipeMove, error) {
	if kind == mr.MoveAccept && d.Pairs != nil {
		if err := pairStep(ctx, d, recipeID, to.RecipeVersion); err != nil {
			return nil, err
		}
	}
	rec, err := d.Store.Move(ctx, mr.MoveRequest{RecipeID: recipeID, Kind: kind, To: to, By: s.deps.Actor(ctx), Reason: reason})
	if errors.Is(err, mr.ErrFollowUp) {
		slog.ErrorContext(ctx, "the move is live; a write after it failed", "recipe", recipeID, "move", rec.SK, "error", err.Error())
	} else if err != nil {
		return nil, err
	}
	m := moveOf(rec)
	return &m, nil
}

// waitingTrain is the newest train run of a version that passed its judge and waits at accept, so an Accept of that
// version takes the model it trained instead of the live one.
func waitingTrain(ctx context.Context, d RecipeDeps, recipeID string, version int) (mr.Run, bool, error) {
	runs, err := d.Store.Runs(ctx, recipeID, 200)
	if err != nil {
		return mr.Run{}, false, err
	}
	newest := -1
	for i := range runs {
		r := &runs[i]
		if r.Flow == mr.FlowTrain && r.State == mr.RunWaiting && r.WaitingBlock == mr.BlockAccept && r.Input.RecipeVersion == version &&
			(newest < 0 || r.StartedAt.After(runs[newest].StartedAt)) {
			newest = i
		}
	}
	if newest < 0 {
		return mr.Run{}, false, nil
	}
	return runs[newest], true, nil
}

func (s *Server) acceptTrained(ctx context.Context, d RecipeDeps, recipeID string, parked mr.Run) (gen.AcceptRecipeResponseObject, error) {
	if d.Pairs != nil {
		if err := pairStep(ctx, d, recipeID, parked.Input.RecipeVersion); err != nil {
			return nil, err
		}
	}
	run, err := s.resume(ctx, d, recipeID, mr.FlowTrain, parked.RunID)
	return gen.AcceptRecipe200JSONResponse{Run: run}, err
}

func pairStep(ctx context.Context, d RecipeDeps, recipeID string, version int) error {
	v, err := d.Store.GetVersion(ctx, recipeID, version)
	if err != nil {
		return err
	}
	r, err := v.Recipe()
	if err != nil || r.Unit.Kind != mr.UnitZoneHour || slices.Contains(mr.Finders, r.Purpose) {
		return err
	}
	if err := d.Pairs.MakePairs(ctx, r, version); err != nil && !errors.Is(err, mr.ErrExists) {
		return err
	}
	return nil
}

func (s *Server) RollbackRecipe(ctx context.Context, req gen.RollbackRecipeRequestObject) (gen.RollbackRecipeResponseObject, error) {
	d, err := s.recipes()
	if err != nil || req.Body == nil {
		return nil, errors.Join(err, &dataset.FieldError{Field: "body", Reason: "name the version or model to go back to"})
	}
	if req.Body.RecipeVersion != nil {
		if err := versionExists(ctx, d, req.Rid, *req.Body.RecipeVersion); err != nil {
			return nil, err
		}
	}
	live, err := d.Store.GetLive(ctx, req.Rid)
	if err != nil {
		return nil, err
	}
	to := mr.Pointer{RecipeVersion: live.RecipeVersion, ModelVersion: live.Champion.Version}
	if req.Body.RecipeVersion != nil {
		to.RecipeVersion = *req.Body.RecipeVersion
	}
	if req.Body.ModelVersion != nil {
		to.ModelVersion = *req.Body.ModelVersion
	}
	move, err := s.move(ctx, d, req.Rid, mr.MoveRollback, to, "rolled back on the recipe page")
	if err != nil {
		return nil, err
	}
	return gen.RollbackRecipe200JSONResponse{Move: move}, nil
}

func (s *Server) ApproveRecipeRun(ctx context.Context, req gen.ApproveRecipeRunRequestObject) (gen.ApproveRecipeRunResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	run, err := s.resume(ctx, d, req.Rid, mr.FlowScore, req.RunId)
	if err != nil {
		return nil, err
	}
	return gen.ApproveRecipeRun200JSONResponse(*run), nil
}

func (s *Server) resume(ctx context.Context, d RecipeDeps, recipeID, flow, runID string) (*gen.RecipeRunStarted, error) {
	if err := d.Store.ApproveRun(ctx, recipeID, flow, runID, s.deps.Actor(ctx)); err != nil {
		return nil, err
	}
	in, err := d.Store.ResumeInput(ctx, recipeID, flow, runID, "r-"+s.deps.NewID())
	if err != nil {
		return nil, err
	}
	out, err := s.startRun(ctx, d, in)
	return &out, err
}

// dropCause removes a failed block's cause from its output, since the cause is the text under CEAP's words and only
// the logs hold it, and turns failure words CEAP's catalogue does not know into CEAP's generic sentence.
func dropCause(out map[string]any) {
	e, ok := out["error"].(map[string]any)
	if !ok {
		return
	}
	delete(e, "cause")
	if w, ok := e["words"].(string); ok {
		e["words"], _ = plain.Guard(w, "")
	}
	if w, ok := out["sentence"].(string); ok {
		out["sentence"], _ = plain.Guard(w, "")
	}
}

func (s *Server) GetRecipeBlockOutput(ctx context.Context, req gen.GetRecipeBlockOutputRequestObject) (gen.GetRecipeBlockOutputResponseObject, error) {
	d, err := s.recipes()
	if err != nil || d.Outputs == nil {
		return nil, errors.Join(err, ErrRecipesOff)
	}
	for _, flow := range []string{mr.FlowScore, mr.FlowTrain, mr.FlowExperiment} {
		run, err := d.Store.GetRun(ctx, req.Rid, flow, req.RunId)
		if errors.Is(err, mr.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		st, ok := run.Blocks[string(req.Block)]
		if !ok || st.OutputKey == "" {
			break
		}
		raw, err := d.Outputs.ReadOutput(ctx, st.OutputKey)
		if err != nil {
			return nil, err
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		OwnerWords(out)
		dropCause(out)
		return gen.GetRecipeBlockOutput200JSONResponse(out), nil
	}
	return nil, fmt.Errorf("block %s of run %s: %w", req.Block, req.RunId, mr.ErrNotFound)
}

func (s *Server) UploadFamilyApp(ctx context.Context, req gen.UploadFamilyAppRequestObject) (gen.UploadFamilyAppResponseObject, error) {
	return s.uploadBlockApp(ctx, req)
}
