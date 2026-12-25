package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

const (
	// FilerWindow is how long after a family is understood the filer has to propose its recipes: the filer runs
	// hourly and once at the moment a family is understood, so a family still without a recipe after two hours is a
	// problem CEAP's own check reports.
	FilerWindow = 2 * time.Hour
	filerLease  = 15 * time.Minute

	FiledProposed  = "filed"
	FiledHas       = "has recipes"
	FiledNotYet    = "not understood yet"
	FiledHeld      = "held by another run"
	FiledSame      = "already filed for these data versions"
	FiledNothing   = "nothing to file"
	FiledFailed    = "failed"
	filerRunPrefix = "filer-"
)

// FileRecipesEvent is what the hourly filer schedule sends to the API function.
type FileRecipesEvent struct {
	FileRecipes string `json:"fileRecipes"`
}

// RecipeFiler is the API function's side of the filer schedule.
type RecipeFiler interface {
	FileRecipes(ctx context.Context, now time.Time) (FileReport, error)
}

// FileReport is what one filer run did to each family.
type FileReport struct {
	Families []FamilyFiling `json:"families"`
}

// FamilyFiling is what the filer did to one family.
type FamilyFiling struct {
	Family  string       `json:"family"`
	State   string       `json:"state"`
	Filed   []string     `json:"filed,omitempty"`
	Refused []mr.Refusal `json:"refused,omitempty"`
	Error   string       `json:"error,omitempty"`
}

// routeRecipeEvents routes the recipe schedule's tick and the filer's hourly run.
func routeRecipeEvents(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	if out, handled, err := routeRecipeTick(ctx, raw, runs); handled {
		return out, true, err
	}
	return routeFileRecipes(ctx, raw, runs)
}

func routeFileRecipes(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	var e FileRecipesEvent
	filer, ok := runs.(RecipeFiler)
	if !ok || json.Unmarshal(raw, &e) != nil || e.FileRecipes == "" {
		return nil, false, nil
	}
	rep, err := filer.FileRecipes(ctx, time.Now().UTC())
	return rep, true, err
}

// FileRecipes proposes recipe version 1 for every understood family that has no recipe: each from CEAP's own reading
// of the family, each through the same save checks a person's recipe passes, none live. A person approves them.
func (s *Server) FileRecipes(ctx context.Context, now time.Time) (FileReport, error) {
	var rep FileReport
	d, err := s.recipes()
	if errors.Is(err, ErrRecipesOff) || s.deps.Catalog == nil {
		return rep, nil
	}
	if err != nil {
		return rep, err
	}
	mains, err := s.familyMains(ctx)
	if err != nil {
		return rep, err
	}
	families := slices.Sorted(slices.Values(uniqueValues(mains)))
	var errs []error
	for _, id := range families {
		got := s.fileFamily(ctx, d, id, now)
		if got.State == FiledFailed {
			errs = append(errs, fmt.Errorf("%s: %s", id, got.Error))
		}
		rep.Families = append(rep.Families, got)
	}
	return rep, errors.Join(errs...)
}

func uniqueValues(m map[string]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range m {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// fileFamily files the proposals of one family, or says why it filed none.
func (s *Server) fileFamily(ctx context.Context, d RecipeDeps, id string, now time.Time) FamilyFiling {
	out := FamilyFiling{Family: id, State: FiledNotYet}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return out
	}
	out.Family = f.ID
	if _, ok := s.familyUnderstood(ctx, f, now); !ok {
		return out
	}
	if has, err := hasRecipes(ctx, d, f.ID); err != nil || has {
		return hasOrFailed(out, err)
	}
	rec := mr.Filing{Owner: fmt.Sprintf("%s%d", filerRunPrefix, now.UnixNano()), Versions: versionsKey(f), At: now.UTC()}
	ok, err := d.Store.ClaimFiling(ctx, f.ID, rec.Owner, rec.Versions, now, filerLease)
	if err != nil || !ok {
		return s.notClaimed(ctx, d, out, rec.Versions, err)
	}
	if has, err := hasRecipes(ctx, d, f.ID); err != nil || has {
		_ = d.Store.FinishFiling(ctx, f.ID, rec)
		return hasOrFailed(out, err)
	}
	if err := s.fileProposals(ctx, d, f, &rec); err != nil {
		return failed(out, err)
	}
	if err := d.Store.FinishFiling(ctx, f.ID, rec); err != nil {
		return failed(out, err)
	}
	out.State, out.Filed, out.Refused = FiledProposed, rec.Filed, rec.Refused
	if len(rec.Filed) == 0 {
		out.State = FiledNothing
	}
	return out
}

func (s *Server) fileProposals(ctx context.Context, d RecipeDeps, f home.Family, rec *mr.Filing) error {
	props := s.proposals(ctx, f)
	for i := range props {
		r := &props[i]
		reason, err := s.fileOne(ctx, d, f, *r)
		if err != nil {
			return err
		}
		if reason != "" {
			rec.Refused = append(rec.Refused, mr.Refusal{RecipeID: r.RecipeID, Title: r.Title, Reason: reason})
			continue
		}
		rec.Filed = append(rec.Filed, r.RecipeID)
	}
	return nil
}

func (s *Server) notClaimed(ctx context.Context, d RecipeDeps, out FamilyFiling, versions string, err error) FamilyFiling {
	if err != nil {
		return failed(out, err)
	}
	out.State = FiledHeld
	if prev, err := d.Store.GetFiling(ctx, out.Family); err == nil && prev.Done && prev.Versions == versions {
		out.State = FiledSame
	}
	return out
}

func hasOrFailed(out FamilyFiling, err error) FamilyFiling {
	if err != nil {
		return failed(out, err)
	}
	out.State = FiledHas
	return out
}

func failed(out FamilyFiling, err error) FamilyFiling {
	out.State, out.Error = FiledFailed, err.Error()
	return out
}

func hasRecipes(ctx context.Context, d RecipeDeps, family string) (bool, error) {
	rows, err := d.Store.List(ctx, family)
	return len(rows) > 0, err
}

// filerRules names the filer's own rules: a new rule set tries again a family it filed nothing for before.
const filerRules = "rules:3"

// versionsKey names the member data versions a filing read and the filer's rules, so new data or new rules let the
// filer try again on a family that still has no recipe.
func versionsKey(f home.Family) string {
	parts := []string{filerRules}
	for _, m := range familyVersions(f) {
		parts = append(parts, fmt.Sprintf("%s:%d", m.dataset, m.version))
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// familyUnderstood says when CEAP first understood any member version of the family: the time its brief was written
// after every other step.
func (s *Server) familyUnderstood(ctx context.Context, f home.Family, now time.Time) (time.Time, bool) {
	if s.deps.Timeline == nil {
		return time.Time{}, false
	}
	var first time.Time
	for _, v := range familyVersions(f) {
		at, ok := s.versionUnderstood(ctx, v, now)
		if ok && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return first, !first.IsZero()
}

func (s *Server) versionUnderstood(ctx context.Context, v memberVersion, now time.Time) (time.Time, bool) {
	marks, err := s.deps.Timeline.ReadMarks(ctx, v.dataset, v.version)
	if err != nil {
		return time.Time{}, false
	}
	for i := range marks {
		if !marks[i].UnderstoodAt.IsZero() {
			return marks[i].UnderstoodAt, true
		}
	}
	if s.deps.Datasets == nil || len(marks) == 0 {
		return time.Time{}, false
	}
	ds, err := s.deps.Datasets.GetDatasetVersion(ctx, v.dataset, v.version)
	if err != nil {
		return time.Time{}, false
	}
	t := timeline.Build(ds, marks, now)
	return t.UnderstoodAt, t.State == timeline.Understood && !t.UnderstoodAt.IsZero()
}

// proposals are the recipes CEAP's own reading of the family supports: each outcome the family's plan can learn,
// each label column with enough positives, and each finder that ran and passed on the family's story table, with the
// unit the reading names (a zone-hour for trips between places, the order or the buyer for a shop, the label table's
// own key for a label).
func (s *Server) proposals(ctx context.Context, f home.Family) []mr.Recipe {
	var out []mr.Recipe
	plan := brain.PlanOutcomes(f)
	for i := range plan.Outcomes {
		o := plan.Outcomes[i]
		if o.Missing != "" || o.Pack != nil {
			continue
		}
		r := mr.FromPlanOutcome(plan, o)
		r.RecipeID, r.Title = filedID(o.Name, f.ID), o.Label
		out = append(out, withProposedSelect(r, f))
	}
	for i := range f.Labels {
		l := f.Labels[i]
		if !l.Learnable() {
			continue
		}
		spec := brain.LabelSpec(f, l)
		r := mr.FromBrainSpec(spec)
		r.RecipeID, r.Title = filedID(spec.Name, f.ID), home.LabelTitle(f, l)
		out = append(out, withProposedSelect(r, f))
	}
	return append(out, s.finderProposals(ctx, f)...)
}

// withProposedSelect gives a proposal that scores units a select rule, so its score flow can pick: the top tenth of
// the rows of its table, between 1 and 10,000. A person changes it before or after approving.
func withProposedSelect(r mr.Recipe, f home.Family) mr.Recipe {
	if _, ok := r.Blocks[mr.BlockSelect]; ok {
		return r
	}
	n := int(min(max(f.Table(r.Table).Rows/10, 1), proposedTopN))
	raw, err := json.Marshal(mr.SelectSettings{Rule: mr.SelectTopN, N: n})
	if err != nil {
		return r
	}
	r.Blocks[mr.BlockSelect] = mr.Block{Source: mr.SourceDefault, Version: 1, Settings: raw}
	return r
}

const proposedTopN = 10_000

func (s *Server) finderProposals(ctx context.Context, f home.Family) []mr.Recipe {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return nil
	}
	byVersion, err := s.modelRuns(ctx, p.Dataset, p.Version)
	if err != nil {
		return nil
	}
	trips := p.Shape == cube.ShapeTrip
	var out []mr.Recipe
	for _, finder := range slices.Sorted(slices.Values(mapKeysOf(mr.FinderPurposes))) {
		runs := findings.RunsOf(byVersion[p.Version], finder)
		if len(runs) == 0 || !finderPassed(runs[0]) {
			continue
		}
		out = append(out, finderProposal(f, p.Dataset, finder, trips))
	}
	return out
}

// finderProposal is one finder recipe on the family's story table, with the unit and blocks CEAP's reading gives it.
func finderProposal(f home.Family, table, finder string, trips bool) mr.Recipe {
	unit := mr.FinderUnit(trips)
	if finder == findings.Segments && !trips {
		unit = entityUnit(f, table)
	}
	r := mr.FinderRecipe(table, finder, unit)
	r.Family, r.RecipeID, r.Title = f.ID, filedID(finder, f.ID), filedFinderTitle(f, finder, table)
	if finder == findings.Forecast && trips {
		r = withTripMeasures(r)
	}
	if r.Purpose == mr.PurposeForecast || r.Purpose == mr.PurposeSegment {
		r = withProposedSelect(r, f)
	}
	return r
}

// entityUnit is the unit a group finder groups on a table that is not trips: the first person, order or trip unit
// CEAP's reading names whose key columns are all columns of the table, or the whole dataset when none is.
func entityUnit(f home.Family, table string) mr.Unit {
	facts := factsOf(f)
	columns := facts.Columns[table]
	for _, kind := range slices.Concat(mr.Persons, []string{mr.UnitOrder, mr.UnitTrip}) {
		key, ok := facts.Units[kind]
		if ok && len(key) > 0 && !slices.ContainsFunc(key, func(c string) bool { return !slices.Contains(columns, c) }) {
			return mr.Unit{Kind: kind, Key: key}
		}
	}
	return mr.FinderUnit(false)
}

// withTripMeasures gives a zone-hour forecast the measure every trip cube counts: rides per zone-hour.
func withTripMeasures(r mr.Recipe) mr.Recipe {
	raw, err := json.Marshal(mr.TargetSettings{Measures: []string{"rides"}})
	if err == nil {
		r.Blocks[mr.BlockTarget] = mr.Block{Source: mr.SourceDefault, Version: 1, Settings: raw}
	}
	return r
}

func finderPassed(r findings.Run) bool {
	return r.State == "succeeded" && (r.Judge == nil || r.Judge.Passed)
}

func mapKeysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func filedFinderTitle(f home.Family, finder, table string) string {
	noun := home.Plural(f.Noun(table))
	switch finder {
	case findings.Forecast:
		return "Forecast the " + noun + " ahead"
	case findings.Segments:
		return "Find the groups among the " + noun
	case findings.Anomalies:
		return "Find the unusual " + noun
	}
	return "Find what changed in the " + noun
}

// filedID is a filed recipe's id: one per outcome and family, so two runs that build the same proposal store it once.
func filedID(name, family string) string {
	if strings.Contains(name, family) {
		return mr.Slug(name)
	}
	return mr.Slug(name + "-" + family)
}

// fileOne stores one proposal as recipe version 1 through the save checks a person's recipe passes, or returns why the
// checks refused it. A version 1 that is already stored is left as it is.
func (s *Server) fileOne(ctx context.Context, d RecipeDeps, f home.Family, r mr.Recipe) (refused string, err error) {
	if why, err := s.acceptRefusal(ctx, f, r); why != "" || err != nil {
		return why, err
	}
	if problems := mr.ProfileProblems(r, personalProfiles(f)); len(problems) > 0 {
		return problems[0].Reason, nil
	}
	raw, err := toMap(r)
	if err != nil {
		return "", err
	}
	checked, problems, err := s.checkRecipe(ctx, f.ID, raw)
	if err != nil {
		return "", err
	}
	if len(problems) > 0 {
		words := make([]string, 0, len(problems))
		for _, p := range problems {
			words = append(words, p.Reason)
		}
		return strings.Join(words, "; "), nil
	}
	err = d.Store.PutVersion(ctx, checked, mr.Version{Version: 1, MadeBy: mr.MadeByCEAP, MadeHow: mr.MadeHowFiler})
	if errors.Is(err, mr.ErrExists) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "", storeBlocks(ctx, d, checked)
}

// acceptRefusal is why Accept would refuse the proposal today, read before filing it so the filer never proposes what a
// person cannot approve: a zone-hour recipe that picks and sends holds back matched pairs, which need the family's
// guidance window.
func (s *Server) acceptRefusal(ctx context.Context, f home.Family, r mr.Recipe) (string, error) {
	if r.Unit.Kind != mr.UnitZoneHour || slices.Contains(mr.Finders, r.Purpose) {
		return "", nil
	}
	qs, _, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		return "", err
	}
	if qs.Guidance == nil || qs.Guidance.DataEnd == "" {
		return strings.TrimSpace("approving it holds back matched zone-hour pairs, and the family has no guidance window yet " + reason), nil
	}
	return "", nil
}

func toMap(r mr.Recipe) (map[string]any, error) {
	body, err := r.Encode()
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(body, &out)
	return out, err
}

// fileUnderstood runs the filer on one family the moment CEAP understood it; a failure waits for the hourly run.
func (s *Server) fileUnderstood(ctx context.Context, id string) {
	d, err := s.recipes()
	if err != nil {
		return
	}
	if got := s.fileFamily(ctx, d, id, s.deps.Now().UTC()); got.State == FiledFailed {
		slog.WarnContext(ctx, "the recipe filer did not file a newly understood family", "family", id, "error", got.Error)
	}
}

// unfiledIssues is CEAP's own check that it proposed recipes: a family understood more than FilerWindow ago with no
// listed recipe is a problem CEAP must fix, with the filer's own reasons when it refused every proposal.
func (s *Server) unfiledIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	d, err := s.recipes()
	if err != nil {
		return nil
	}
	now := s.deps.Now().UTC()
	at, ok := s.familyUnderstood(ctx, f, now)
	if !ok || now.Sub(at) < FilerWindow {
		return nil
	}
	rows, err := d.Store.List(ctx, f.ID)
	if err != nil {
		return nil
	}
	for _, r := range rows {
		if !r.Hidden && !isTestRecipe(r.RecipeID, r.Title) {
			return nil
		}
	}
	return []gen.QualityIssue{unfiledIssue(f.ID, at, s.filingWhy(ctx, d, f.ID))}
}

func (s *Server) filingWhy(ctx context.Context, d RecipeDeps, family string) string {
	rec, err := d.Store.GetFiling(ctx, family)
	switch {
	case errors.Is(err, mr.ErrNotFound):
		return "The recipe filer has not run on it."
	case err != nil:
		return "The recipe filer's record cannot be read."
	case !rec.Done:
		return "The recipe filer started on it and did not finish."
	case len(rec.Filed) > 0:
		return "Every recipe the filer proposed is hidden."
	case len(rec.Refused) == 0:
		return "CEAP's reading found nothing in it that a recipe can learn or find."
	}
	words := make([]string, 0, len(rec.Refused))
	for _, r := range rec.Refused {
		words = append(words, fmt.Sprintf("%s: %s", r.Title, r.Reason))
	}
	return "The save checks refused every proposal (" + strings.Join(words, "; ") + ")."
}

func unfiledIssue(family string, at time.Time, why string) gen.QualityIssue {
	sev := "medium"
	label := fmt.Sprintf("CEAP understood this family on %s but proposed no recipe for it. %s", at.UTC().Format("2 January 2006 at 15:04 UTC"), why)
	return gen.QualityIssue{Id: "recipes-unfiled", Label: label, Dataset: family, Count: 1, Unit: "families", FixBy: "ceap", Severity: &sev}
}
