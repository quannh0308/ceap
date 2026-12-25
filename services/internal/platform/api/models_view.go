package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// Model kinds a page draws; a training path that records another kind still fills the same fields.
const (
	kindClassifier = "classifier"
	kindForecast   = "forecast"
	kindSegments   = "segments"
	kindRanker     = "ranker"
	// viewVersions is how many versions, newest first, a model page lists.
	viewVersions = 8
	// exampleGroups is how many score groups from each end a model page shows as examples.
	exampleGroups = 3
)

type brainCacheKey struct{}

// skipViewChecks marks a list read for one model page, which checks only the page it serves.
type skipViewChecks struct{}

// brainCache keeps each family's What CEAP learned for one request, so a list that builds every model's page reads
// each family once.
type brainCache struct {
	mu  sync.Mutex
	got map[string]*brainRead
}

type brainRead struct {
	once sync.Once
	b    gen.DataBrain
	err  error
}

func withBrainCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, brainCacheKey{}, &brainCache{got: map[string]*brainRead{}})
}

func (s *Server) cachedBrain(ctx context.Context, family string) (gen.DataBrain, error) {
	read := func() (gen.DataBrain, error) {
		got, err := s.GetDataBrain(ctx, gen.GetDataBrainRequestObject{Id: family})
		if err != nil {
			return gen.DataBrain{}, err
		}
		b, ok := got.(gen.GetDataBrain200JSONResponse)
		if !ok {
			return gen.DataBrain{}, fmt.Errorf("read what CEAP learned for %s: no data", family)
		}
		return gen.DataBrain(b), nil
	}
	c, ok := ctx.Value(brainCacheKey{}).(*brainCache)
	if !ok {
		return read()
	}
	c.mu.Lock()
	r, ok := c.got[family]
	if !ok {
		r = &brainRead{}
		c.got[family] = r
	}
	c.mu.Unlock()
	r.once.Do(func() { r.b, r.err = read() })
	return r.b, r.err
}

// GetModelView is one model as a page, for any model on the caller's Models list: the list is read with the caller's
// own reach, so a model outside it reads as not found.
func (s *Server) GetModelView(ctx context.Context, req gen.GetModelViewRequestObject) (gen.GetModelViewResponseObject, error) {
	items, err := s.listedModels(ctx)
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(items, func(r gen.ModelRow) bool { return r.Ref == req.Name })
	if at < 0 {
		return gen.GetModelView404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: "no such model on your Models list", Details: []any{}}}, nil
	}
	r := items[at]
	row := &r
	v := s.buildModelView(ctx, row)
	applyView(row, &v)
	s.recordModelViewCheck(ctx, row, &v)
	return gen.GetModelView200JSONResponse(v), nil
}

// listedRows keeps the Models rows one person just read for a short while, so a model page opened from the list does
// not read the whole list again; a page opened later reads it fresh.
type listedRows struct {
	mu  sync.Mutex
	got map[string]listedAt
}

type listedAt struct {
	at    time.Time
	items []gen.ModelRow
}

const listedRowsFor = 60 * time.Second

var modelRowsOf = listedRows{got: map[string]listedAt{}}

// listedModels is the caller's Models rows, as the model page finds its row by: kept for a minute per person.
func (s *Server) listedModels(ctx context.Context) ([]gen.ModelRow, error) {
	who := fmt.Sprintf("%p|%s|%s", s, s.deps.Person(ctx), s.deps.Actor(ctx))
	now := time.Now()
	modelRowsOf.mu.Lock()
	kept, ok := modelRowsOf.got[who]
	modelRowsOf.mu.Unlock()
	if ok && now.Sub(kept.at) < listedRowsFor {
		return kept.items, nil
	}
	listed, err := s.ListModels(context.WithValue(ctx, skipViewChecks{}, true), gen.ListModelsRequestObject{})
	if err != nil {
		return nil, err
	}
	items := listed.(gen.ListModels200JSONResponse).Items
	s.keepListed(ctx, items)
	return items, nil
}

// keepListed keeps the rows a person's Models list just served, for the model page they may open next.
func (s *Server) keepListed(ctx context.Context, items []gen.ModelRow) {
	who := fmt.Sprintf("%p|%s|%s", s, s.deps.Person(ctx), s.deps.Actor(ctx))
	modelRowsOf.mu.Lock()
	modelRowsOf.got[who] = listedAt{at: time.Now(), items: slices.Clone(items)}
	modelRowsOf.mu.Unlock()
}

// buildModelView fills a model page from the records of the path that made the model.
func (s *Server) buildModelView(ctx context.Context, row *gen.ModelRow) gen.ModelView {
	v := gen.ModelView{Ref: row.Ref, Title: optionalText(row.Name), Family: row.Family, Version: row.Version, Predicts: optionalText(row.Outcome)}
	v.UsedBy = usesOf(row)
	v.Health = &gen.ModelViewHealth{State: optionalText(row.Health.State), Reason: optionalText(plain.Text(row.Health.Reason)), Link: row.Health.Link}
	absent := map[string]string{}
	switch rid := recipeOfLink(row.Link); {
	case rid != "":
		s.addRecipeFacts(ctx, &v, row, rid, absent)
	case row.Path == "program":
		s.addProgramFacts(ctx, &v, row, absent)
	default:
		s.addLearnedFacts(ctx, &v, row, absent)
		if v.Verdict != nil {
			v.Verdict.Text = optionalText(strings.TrimSpace(derefText(v.Verdict.Text) + " " + learnedSource(row) + " " + s.recipeTrainedNote(ctx, row)))
		}
	}
	if v.Kind == nil {
		v.Kind = optionalText(kindClassifier)
	}
	fillAbsent(&v, absent)
	return v
}

// recipeOfLink is the recipe id a Models row links to, or "" for a model that is not a recipe's.
func recipeOfLink(link string) string {
	_, rest, ok := strings.Cut(link, "/recipes/")
	if !ok {
		return ""
	}
	rid, _, _ := strings.Cut(rest, "/")
	return rid
}

// usesOf are the actions a Models row drives, as the list records them.
func usesOf(row *gen.ModelRow) *[]gen.ModelViewUse {
	out := []gen.ModelViewUse{}
	for _, d := range derefDrives(row.Drives) {
		use := gen.ModelViewUse{Title: optionalText(d.Title), Kind: ptrOf(gen.ModelViewUseKindAction), State: optionalText(d.State)}
		if f := derefText(row.Family); f != "" {
			use.Link = optionalText("/data/" + f + "/actions")
		}
		out = append(out, use)
	}
	return &out
}

func derefDrives(p *[]gen.ModelDrive) []gen.ModelDrive {
	if p == nil {
		return nil
	}
	return *p
}

func ptrOf[T any](v T) *T { return &v }

// fillAbsent names every page block the records left empty, with why, so a page never draws a block from nothing.
func fillAbsent(v *gen.ModelView, why map[string]string) {
	has := map[string]bool{
		"verdict": v.Verdict != nil, "chart": v.Chart != nil, "drivers": v.Drivers != nil && len(*v.Drivers) > 0,
		"examples": v.Examples != nil, "versions": v.Versions != nil && len(*v.Versions) > 0, "lineage": v.Lineage != nil,
	}
	out := []gen.ModelViewAbsent{}
	for _, block := range []string{"verdict", "chart", "drivers", "examples", "versions", "lineage"} {
		if has[block] {
			continue
		}
		reason := why[block]
		if reason == "" {
			reason = "CEAP has no record of it for this model."
		}
		out = append(out, gen.ModelViewAbsent{Block: optionalText(block), Reason: optionalText(reason)})
	}
	if reason := why["charts"]; reason != "" {
		out = append(out, gen.ModelViewAbsent{Block: optionalText("charts"), Reason: optionalText(reason)})
	}
	v.Absent = &out
}

// measure is one recorded measure of a model and its baseline, with the gate that judged it.
type measure struct {
	name, baselineName, words string
	model, baseline           float64
	low, high                 *float64
	higherBetter, passed      bool
	failed                    string
}

// verdictOf says how a model does against its baseline: it beats it when its gate passed, it loses when its measure
// is no better than the baseline's, and it is even when it is better but not by its gate's bar.
func verdictOfMeasure(m measure) *gen.ModelViewVerdict {
	better := m.model > m.baseline
	if !m.higherBetter {
		better = m.model < m.baseline
	}
	state, tail := gen.ModelViewVerdictStateEven, " It is better, but not by enough to pass its check"
	switch {
	case m.passed:
		state, tail = gen.ModelViewVerdictStateBeats, " It beats the baseline and passed its check."
	case !better:
		state, tail = gen.ModelViewVerdictStateLoses, " It does no better than the baseline, so the baseline is what CEAP uses."
	}
	if state == gen.ModelViewVerdictStateEven {
		if m.failed != "" {
			tail += ": " + plain.Text(m.failed)
		}
		tail += "."
	}
	return &gen.ModelViewVerdict{State: &state, Text: optionalText(m.words + tail), Measure: optionalText(m.name), Model: ptrOf(m.model), Baseline: ptrOf(m.baseline),
		BaselineName: optionalText(m.baselineName), Low: m.low, High: m.high, HigherIsBetter: ptrOf(m.higherBetter)}
}

// aucWords says an AUC as pairs ranked the right way round, the model's and its baseline's.
func aucWords(model, baseline float64, baselineName string) string {
	return fmt.Sprintf("It ranks %d of 100 pairs the right way round; %s ranks %d.", pairs(model), baselineName, pairs(baseline))
}

func pairs(auc float64) int { return int(math.Round(100 * auc)) }

// prWords says a PR-AUC as how often the rows ranked first hold the outcome, the model's and its baseline's.
func prWords(model, baseline float64, baselineName string) string {
	return fmt.Sprintf("Of the rows it ranks first, %.0f%% hold the outcome on average; for %s it is %.0f%%.", 100*model, baselineName, 100*baseline)
}

// ruleName is how a page names a rule baseline.
func ruleName(label string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return "the simple rule"
	}
	label = snakeName.ReplaceAllStringFunc(label, func(w string) string { return plain.ColumnName(w, "") })
	return fmt.Sprintf("the simple rule (%s)", strings.ToLower(label[:1])+label[1:])
}

var snakeName = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)

// curveOf reads the recorded gains, ROC and precision points of a judge or trust record.
func curveOf(raw any) []gen.ModelCurvePoint {
	body, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []gen.ModelCurvePoint
	if json.Unmarshal(body, &out) != nil {
		return nil
	}
	return out
}

func gainsChart(curve []gen.ModelCurvePoint, measureName, source string) *gen.ModelViewChart {
	return &gen.ModelViewChart{Kind: optionalText("gains"), Curve: &curve, Measure: optionalText(measureName), Source: optionalText(source)}
}

// groupsOf turns recorded calibration bins, lowest chance first, into the top and bottom score groups of a page:
// counts and rates only, never who.
func groupsOf(bins []gen.ModelExampleGroup, noun string) *gen.ModelViewExamples {
	if len(bins) == 0 {
		return nil
	}
	n := min(exampleGroups, len(bins)/2)
	top, bottom := slices.Clone(bins[len(bins)-n:]), slices.Clone(bins[:n])
	slices.Reverse(top)
	label := func(gs []gen.ModelExampleGroup, end string) []gen.ModelExampleGroup {
		for i := range gs {
			gs[i].Label = optionalText(fmt.Sprintf("%s score group %d of %d", end, i+1, len(bins)))
		}
		return gs
	}
	return &gen.ModelViewExamples{Unit: optionalText(noun), Top: ptrOf(label(top, "Highest")), Bottom: ptrOf(label(bottom, "Lowest")),
		Note: optionalText(fmt.Sprintf("Test %s grouped by the chance the model gave them: how many there are, the chance it gave and how many had the outcome. CEAP shows counts only, never who.", noun))}
}

// addBrainFacts reads a model CEAP learned from a family's own outcomes: its card on What CEAP learned and its
// versions in the registry.
func (s *Server) addLearnedFacts(ctx context.Context, v *gen.ModelView, row *gen.ModelRow, absent map[string]string) {
	name, family := splitRef(row.Ref)
	m := s.learnedModel(ctx, family, name, absent)
	if m == nil {
		return
	}
	v.ForWhom = optionalText(plural(m.Entity))
	v.Kind = optionalText(kindClassifier)
	if m.Use != nil {
		v.Decision = optionalText(m.Use.Text)
	}
	if m.Action != nil {
		v.Decision = optionalText(m.Action.Text)
	}
	v.Drivers = wordDrivers(m.Drivers)
	versions, curves := s.registryVersions(ctx, row.Ref)
	switch {
	case m.Auc != nil && m.RuleAuc != nil:
		s.addLearnedMeasure(v, m, curves)
	case m.Card != nil:
		s.addCardMeasure(ctx, v, family, name, m.Card, absent)
	default:
		why := plain.Text(derefText(m.Reason))
		absent["verdict"] = "This model has not been trained yet: " + why
		v.Verdict = &gen.ModelViewVerdict{State: ptrOf(gen.ModelViewVerdictStateNotTrained), Text: optionalText("Not trained yet: " + why)}
	}
	addLearnedRecords(v, m, versions, family)
}

// learnedModel is the model of a family's What CEAP learned by its name, or nil with why.
func (s *Server) learnedModel(ctx context.Context, family, name string, absent map[string]string) *gen.LearnedModel {
	if family == "" {
		return nil
	}
	b, err := s.cachedBrain(ctx, family)
	if err != nil {
		absent["verdict"] = "CEAP could not read what it learned for this data."
		return nil
	}
	at := slices.IndexFunc(b.Models, func(m gen.LearnedModel) bool { return m.Name == name })
	if at < 0 {
		absent["verdict"] = "What CEAP learned holds no record of this model."
		return nil
	}
	return &b.Models[at]
}

// addLearnedRecords are the examples, versions, lineage and runs a learned model's records hold.
func addLearnedRecords(v *gen.ModelView, m *gen.LearnedModel, versions []gen.ModelViewVersion, family string) {
	if m.Trust != nil && m.Trust.Reliability != nil {
		bins := make([]gen.ModelExampleGroup, 0, len(*m.Trust.Reliability))
		for _, r := range *m.Trust.Reliability {
			bins = append(bins, gen.ModelExampleGroup{Rows: ptrOf(r.Examples), Chance: ptrOf(r.Predicted), Observed: ptrOf(r.Observed)})
		}
		v.Examples = groupsOf(bins, derefText(v.ForWhom))
	}
	switch {
	case len(versions) > 0:
		v.Versions = &versions
	case m.TrainedAt != nil:
		v.Versions = &[]gen.ModelViewVersion{{Version: m.Version, TrainedAt: optionalText(m.TrainedAt.UTC().Format(time.RFC3339)), State: ptrOf(stateOfLearned(m.State)), Reason: optionalText(plain.Text(derefText(m.Reason)))}}
	}
	v.Lineage = lineageOf(m.Recipe)
	if m.TrainedAt != nil {
		v.Health.LastTrain = &gen.ModelViewRun{At: optionalText(m.TrainedAt.UTC().Format(time.RFC3339)), State: optionalText(m.State), Link: optionalText("/data/" + family + "/brain")}
	}
	if m.Card != nil {
		addCardRun(v, m.Card, family)
	}
}

// addLearnedMeasure is the verdict and chart of a model learned against its rule, from its card and the newest
// registry version's trust record.
func (s *Server) addLearnedMeasure(v *gen.ModelView, m *gen.LearnedModel, curves map[int][]gen.ModelCurvePoint) {
	base := ruleName(derefText(m.RuleLabel))
	me := measure{name: "pairs ranked the right way round, of 100", baselineName: base, words: aucWords(*m.Auc, *m.RuleAuc, base), model: *m.Auc, baseline: *m.RuleAuc,
		higherBetter: true, passed: m.State == "champion", failed: failedBar(derefText(m.Reason))}
	if m.Trust != nil && m.Trust.Intervals != nil && m.Trust.Intervals.AucGap != nil {
		me.low, me.high = &m.Trust.Intervals.AucGap.Low, &m.Trust.Intervals.AucGap.High
	}
	v.Verdict = verdictOfMeasure(me)
	if m.Version != nil && len(curves[*m.Version]) > 0 {
		v.Chart = gainsChart(curves[*m.Version], me.name, "the test rows of this version, as its training run recorded them")
	}
}

// failedBar is the bar a gate line says the model missed, after its colon, or "".
func failedBar(reason string) string {
	_, after, ok := strings.Cut(reason, ": ")
	if !ok {
		return ""
	}
	return after
}

// addCardMeasure is the verdict of a label or spec outcome's first or gated model, from its card and the judge it
// recorded.
func (s *Server) addCardMeasure(ctx context.Context, v *gen.ModelView, family, name string, c *gen.OutcomeCard, absent map[string]string) {
	base := ruleName(derefText(c.Rule))
	passed := c.Passed != nil && *c.Passed
	failed := strings.Join(derefStrings(c.Failed), "; ")
	switch {
	case c.Rare != nil && *c.Rare && c.PrAuc != nil && c.RulePrAuc != nil:
		v.Verdict = verdictOfMeasure(measure{name: "share of top-ranked rows with the outcome (PR-AUC)", baselineName: base, words: prWords(*c.PrAuc, *c.RulePrAuc, base),
			model: *c.PrAuc, baseline: *c.RulePrAuc, low: c.PrAucGapLow, high: c.PrAucGapHigh, higherBetter: true, passed: passed, failed: failed})
	case c.Auc != nil && c.RuleAuc != nil:
		v.Verdict = verdictOfMeasure(measure{name: "pairs ranked the right way round, of 100", baselineName: base, words: aucWords(*c.Auc, *c.RuleAuc, base),
			model: *c.Auc, baseline: *c.RuleAuc, low: c.AucGapLow, high: c.AucGapHigh, higherBetter: true, passed: passed, failed: failed})
	default:
		reason := plain.Text(derefText(c.Reason))
		absent["verdict"] = "Its run measured no score against a baseline: " + reason
		v.Verdict = &gen.ModelViewVerdict{State: ptrOf(gen.ModelViewVerdictStateNotTrained), Text: optionalText("No measure yet: " + reason)}
	}
	if v.Drivers == nil || len(*v.Drivers) == 0 {
		v.Drivers = wordDrivers(c.Drivers)
	}
	s.addCardRecords(ctx, v, family, name, absent)
}

// addCardRecords are the chart and examples the judge of a label or spec outcome's run recorded.
func (s *Server) addCardRecords(ctx context.Context, v *gen.ModelView, family, name string, absent map[string]string) {
	if s.deps.Home.Blobs == nil {
		return
	}
	st, found, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, family, name)
	if err != nil {
		return
	}
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return
	}
	card := s.modelsCard(ctx, f, name, st, found)
	if card == nil {
		return
	}
	if curve := curveOf(card.Judge["curves"]); len(curve) > 0 && v.Verdict != nil {
		v.Chart = gainsChart(curve, derefText(v.Verdict.Measure), "the full test window of this run, as its judge recorded it")
	} else {
		absent["chart"] = "This run recorded no score curve; runs since this release record one."
	}
	if bins := chanceGroups(card.Judge["groups"]); len(bins) > 0 {
		v.Examples = groupsOf(bins, derefText(v.ForWhom))
	} else {
		absent["examples"] = "This run recorded no score groups; runs since this release record them."
	}
}

// chanceGroups reads a judge's recorded chance groups, lowest chance first.
func chanceGroups(raw any) []gen.ModelExampleGroup {
	body, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []gen.ModelExampleGroup
	if json.Unmarshal(body, &out) != nil {
		return nil
	}
	return out
}

func addCardRun(v *gen.ModelView, c *gen.OutcomeCard, family string) {
	run := gen.ModelViewRun{State: optionalText(c.State), Seconds: c.Seconds, CostUsd: c.CostUsd, Link: optionalText("/data/" + family + "/brain")}
	if c.TrainedAt != nil {
		run.At = optionalText(c.TrainedAt.UTC().Format(time.RFC3339))
	}
	v.Health.LastTrain = &run
	if c.Scores != nil && c.Scores.Scored != nil {
		v.Health.LastScore = &gen.ModelViewRun{State: optionalText(fmt.Sprintf("scored %s rows", plainCount(*c.Scores.Scored)))}
	}
}

func plainCount(n int64) string { return plain.Text(fmt.Sprint(n)) }

func stateOfLearned(state string) gen.ModelViewVersionState {
	switch state {
	case "champion", "passed":
		return gen.ModelViewVersionStatePromoted
	case "rejected", "refused":
		return gen.ModelViewVersionStateRefused
	case "retired":
		return gen.ModelViewVersionStateRetired
	case "candidate", "training", "running":
		return gen.ModelViewVersionStateCandidate
	}
	return gen.ModelViewVersionStateFailed
}

// registryVersions are a model's versions in the registry, newest first, with why each was promoted or refused, and
// the score curve each version's trust record holds.
func (s *Server) registryVersions(ctx context.Context, ref string) (out []gen.ModelViewVersion, curves map[int][]gen.ModelCurvePoint) {
	curves = map[int][]gen.ModelCurvePoint{}
	if s.deps.Models.Registry == nil {
		return nil, curves
	}
	view, err := registry.DescribeModel(ctx, s.deps.Models.Registry, ref)
	if err != nil {
		return nil, curves
	}
	champion := 0
	if view.Champion != nil {
		champion = view.Champion.Version
	}
	if champion == 0 {
		champion = newestChampion(view.Versions)
	}
	out = []gen.ModelViewVersion{}
	for i := range view.Versions {
		if i == viewVersions {
			break
		}
		r := &view.Versions[i]
		out = append(out, registryVersion(r, champion))
		if c := trustCurve(r.Trust); len(c) > 0 {
			curves[r.Version] = c
		}
	}
	return out, curves
}

// newestChampion is the newest version whose status says champion, for a model whose registry holds no champion
// pointer, or 0.
func newestChampion(versions []registry.Version) int {
	best := 0
	for i := range versions {
		if versions[i].Status == "champion" && versions[i].Version > best {
			best = versions[i].Version
		}
	}
	return best
}

// registryVersion is one registry version on a page: its gate result in words and its measure against the rule.
func registryVersion(r *registry.Version, champion int) gen.ModelViewVersion {
	state := stateOfLearned(r.Status)
	if r.Status == "failed_checks" || r.Status == "no_labels" {
		state = gen.ModelViewVersionStateFailed
	}
	out := gen.ModelViewVersion{Version: ptrOf(r.Version), TrainedAt: optionalText(r.TrainedAt), State: &state, Live: ptrOf(r.Version == champion),
		Reason: optionalText(versionWords(r))}
	if r.Metrics.AUC > 0 {
		out.Model = ptrOf(r.Metrics.AUC)
		out.Baseline = r.Metrics.RuleAUC
	}
	return out
}

// versionWords says why a version was promoted or refused, from the gate line its record holds.
func versionWords(r *registry.Version) string {
	why := failedBar(r.Reason)
	switch {
	case r.Status == "champion":
		return "Promoted: it passed its check against the rule."
	case why != "":
		return "Refused: " + plain.Text(why) + "."
	}
	return plain.Text(r.Reason)
}

// trustCurve reads the score curve a version's trust record holds.
func trustCurve(raw string) []gen.ModelCurvePoint {
	var t struct {
		Curves []gen.ModelCurvePoint `json:"curves"`
	}
	if raw == "" || json.Unmarshal([]byte(raw), &t) != nil {
		return nil
	}
	return t.Curves
}

// plainDrivers are a model's drivers with each column put in words by the shared wording layer.
func wordDrivers(in *[]gen.Driver) *[]gen.Driver {
	if in == nil {
		return nil
	}
	out := make([]gen.Driver, 0, len(*in))
	for _, d := range *in {
		label := d.Label
		if label == "" || label == d.Feature {
			label = plain.ColumnName(d.Feature, "")
		}
		d.Label = plain.Text(label)
		out = append(out, d)
	}
	return &out
}

// plural is the plural noun of the rows a model scores.
func plural(entity string) string {
	entity = strings.TrimSpace(strings.ReplaceAll(entity, "_", " "))
	switch {
	case entity == "":
		return "rows"
	case strings.HasSuffix(entity, "s"):
		return entity
	case strings.HasSuffix(entity, "y") && !strings.HasSuffix(entity, "ey"):
		return strings.TrimSuffix(entity, "y") + "ies"
	}
	return entity + "s"
}

// lineageOf is the data and code a learned model's recipe records.
func lineageOf(r *gen.Recipe) *gen.ModelViewLineage {
	if r == nil {
		return nil
	}
	out := gen.ModelViewLineage{}
	if r.Data != nil {
		tables := make([]gen.ModelViewTable, 0, len(*r.Data))
		for _, d := range *r.Data {
			tables = append(tables, gen.ModelViewTable{Dataset: optionalText(d.Dataset), Version: ptrOf(d.Version), Snapshot: d.Snapshot})
		}
		out.Tables = &tables
	}
	if r.Split != nil && r.Split.Rule != nil {
		out.Split = optionalText(*r.Split.Rule)
	}
	if r.Code != nil {
		var parts []string
		if r.Code.GitSha != nil {
			parts = append(parts, "CEAP code "+*r.Code.GitSha)
		}
		if r.Code.Xgboost != nil {
			parts = append(parts, "xgboost "+*r.Code.Xgboost)
		}
		out.Code = optionalText(strings.Join(parts, ", "))
	}
	if r.Path != nil {
		out.Job = optionalText("CEAP's " + *r.Path + " training job")
	}
	return &out
}

// kindOfPurpose is the model kind a recipe purpose trains.
func kindOfPurpose(purpose string) string {
	switch purpose {
	case mr.PurposeClassify:
		return kindClassifier
	case mr.PurposeForecast:
		return kindForecast
	case mr.PurposeSegment:
		return kindSegments
	case mr.PurposeRank:
		return kindRanker
	}
	return purpose
}

// judged is what a recipe model's judge block recorded.
type judged struct {
	Data struct {
		Kind     string                     `json:"kind"`
		Main     string                     `json:"main"`
		Passed   bool                       `json:"passed"`
		Sentence string                     `json:"sentence"`
		Metrics  map[string]json.RawMessage `json:"metrics"`
	} `json:"data"`
}

func (s *Server) readJudged(ctx context.Context, d RecipeDeps, key string) (judged, bool) {
	var j judged
	if key == "" || d.Outputs == nil {
		return j, false
	}
	raw, err := d.Outputs.ReadOutput(ctx, key)
	if err != nil || json.Unmarshal(raw, &j) != nil {
		return j, false
	}
	return j, true
}

// addRecipeFacts reads a model a recipe trained: its live pointer, its trained versions and their judges, and the
// recipe's runs.
func (s *Server) addRecipeFacts(ctx context.Context, v *gen.ModelView, row *gen.ModelRow, rid string, absent map[string]string) {
	d := s.deps.Recipes
	if d.Store == nil {
		return
	}
	live, err := d.Store.GetLive(ctx, rid)
	if err != nil || live.Champion.Version == 0 {
		var ok bool
		if live, ok = newestTrained(ctx, d, rid); !ok {
			absent["versions"] = "This recipe has trained no model yet."
			why := strings.TrimPrefix(row.Verdict, "Not trained yet: ")
			absent["verdict"] = "This model has not been trained yet: " + why
			v.Verdict = &gen.ModelViewVerdict{State: ptrOf(gen.ModelViewVerdictStateNotTrained), Text: optionalText("Not trained yet: " + why)}
			return
		}
	}
	ver, err := d.Store.GetVersion(ctx, rid, live.RecipeVersion)
	if err != nil {
		return
	}
	r, err := ver.Recipe()
	if err != nil {
		return
	}
	family := derefText(row.Family)
	v.Kind = optionalText(kindOfPurpose(r.Purpose))
	v.ForWhom = optionalText(mr.UnitPlural(r.Unit.Kind))
	v.Decision = optionalText(fmt.Sprintf("The recipe %q acts on its scores.", row.Name))
	state := "live"
	if row.Decider == "none" {
		state = "not live"
	}
	uses := append(derefUses(v.UsedBy),
		gen.ModelViewUse{Title: optionalText(row.Name), Link: optionalText("/data/" + family + "/recipes/" + rid), Kind: ptrOf(gen.ModelViewUseKindRecipe), State: optionalText(state)},
		gen.ModelViewUse{Title: optionalText("Its flows on the Pipeline"), Link: optionalText("/data/" + family + "/pipeline"), Kind: ptrOf(gen.ModelViewUseKindFlow)})
	v.UsedBy = &uses
	s.addRecipeVersions(ctx, d, v, rid, live, absent)
	s.addRecipeRuns(ctx, d, v, rid, family)
	s.addChampionMade(ctx, d, v, rid, live.Champion.Version, r, absent)
	s.addRecipeHealth(ctx, v, row.Ref)
}

// addRecipeVersions are a recipe's trained models, newest first, each with its judge's words, and the live model's
// verdict, chart, drivers and examples.
func (s *Server) addRecipeVersions(ctx context.Context, d RecipeDeps, v *gen.ModelView, rid string, live mr.Live, absent map[string]string) {
	models, err := d.Store.Models(ctx, rid)
	if err != nil {
		return
	}
	slices.Reverse(models)
	versions := []gen.ModelViewVersion{}
	var newer []versionJudged
	for i := range models[:min(len(models), viewVersions)] {
		m := &models[i]
		j, ok := s.readJudged(ctx, d, m.JudgeKey)
		if ok && m.Version > live.Champion.Version {
			newer = append(newer, versionJudged{m.Version, m.Passed, j})
		}
		state := gen.ModelViewVersionStateRefused
		if m.Passed {
			state = gen.ModelViewVersionStatePromoted
		}
		out := gen.ModelViewVersion{Version: ptrOf(m.Version), TrainedAt: optionalText(m.TrainedAt.UTC().Format(time.RFC3339)), State: &state, Live: ptrOf(m.Version == live.Champion.Version)}
		if !ok {
			versions = append(versions, out)
			continue
		}
		out.Reason = optionalText(plain.Text(j.Data.Sentence))
		if me, has := recipeMeasure(&j); has {
			out.Model, out.Baseline = ptrOf(me.model), ptrOf(me.baseline)
		}
		versions = append(versions, out)
		if m.Version == live.Champion.Version {
			s.addJudgedFacts(v, &j, absent)
		}
	}
	v.Versions = &versions
	s.fillFromNewer(v, newer, live.Champion.Version, absent)
}

type versionJudged struct {
	version int
	passed  bool
	j       judged
}

// fillFromNewer draws the chart, drivers and examples the live model's judge did not record from the newest version
// trained after it that did, and says which version they come from, so a refused retrain still shows what it found.
func (s *Server) fillFromNewer(v *gen.ModelView, newer []versionJudged, live int, absent map[string]string) {
	for i := range newer {
		n := &newer[i]
		tmp := gen.ModelView{ForWhom: v.ForWhom}
		s.addJudgedFacts(&tmp, &n.j, map[string]string{})
		state := "refused"
		if n.passed {
			state = "passed its check but is not live"
		}
		from := fmt.Sprintf("version %d, the newest trained (%s); the live version %d recorded none", n.version, state, live)
		if v.Chart == nil && tmp.Chart != nil {
			tmp.Chart.Source = optionalText(from)
			v.Chart = tmp.Chart
			delete(absent, "chart")
		}
		if (v.Drivers == nil || len(*v.Drivers) == 0) && tmp.Drivers != nil {
			v.Drivers = tmp.Drivers
			delete(absent, "drivers")
		}
		if v.Examples == nil && tmp.Examples != nil {
			tmp.Examples.Note = optionalText(derefText(tmp.Examples.Note) + " From " + from + ".")
			v.Examples = tmp.Examples
			delete(absent, "examples")
		}
	}
}

func derefUses(p *[]gen.ModelViewUse) []gen.ModelViewUse {
	if p == nil {
		return nil
	}
	return *p
}

// recipeMeasure is a recipe judge's main measure against its baseline, for any purpose that records one.
func recipeMeasure(j *judged) (measure, bool) {
	switch j.Data.Kind {
	case mr.PurposeForecast:
		main, fm, ok := readForecastJudge(mustJSON(j))
		if !ok {
			return measure{}, false
		}
		b := bandsInOrder(fm)[0]
		base := "the same hour a week earlier"
		var score struct {
			Bands map[string]struct {
				BaselineWape float64 `json:"baselineWape"`
			} `json:"bands"`
		}
		_ = json.Unmarshal(j.Data.Metrics[main], &score)
		bw := score.Bands[b.Days].BaselineWape
		words := fmt.Sprintf("On %s, days %s ahead, it is off by %.1f%%; %s is off by %.1f%%.", plain.ColumnName(main, ""), b.Days, 100*b.WAPE, base, 100*bw)
		return measure{name: "error on " + plain.ColumnName(main, "") + " (WAPE)", baselineName: base, words: words, model: b.WAPE, baseline: bw, passed: j.Data.Passed}, true
	case mr.PurposeSegment:
		return measure{}, false
	}
	var m map[string]any
	if json.Unmarshal(mustJSON(j.Data.Metrics), &m) != nil {
		return measure{}, false
	}
	base := ruleName("")
	if rare, _ := m["rare"].(bool); rare {
		low, high := number(m["pr_auc_low"]), number(m["pr_auc_high"])
		return measure{name: "share of top-ranked rows with the outcome (PR-AUC)", baselineName: base, words: prWords(number(m["pr_auc"]), number(m["rule_pr_auc"]), base),
			model: number(m["pr_auc"]), baseline: number(m["rule_pr_auc"]), low: &low, high: &high, higherBetter: true, passed: j.Data.Passed, failed: failedList(m["failed"])}, m["pr_auc"] != nil
	}
	low, high := number(m["auc_low"]), number(m["auc_high"])
	return measure{name: "pairs ranked the right way round, of 100", baselineName: base, words: aucWords(number(m["auc"]), number(m["rule_auc"]), base),
		model: number(m["auc"]), baseline: number(m["rule_auc"]), low: &low, high: &high, higherBetter: true, passed: j.Data.Passed, failed: failedList(m["failed"])}, m["auc"] != nil
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func number(v any) float64 {
	f, _ := v.(float64)
	return f
}

func failedList(v any) string {
	list, _ := v.([]any)
	parts := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

// addJudgedFacts are the verdict, chart, drivers and examples of the live model, from its judge record.
func (s *Server) addJudgedFacts(v *gen.ModelView, j *judged, absent map[string]string) {
	if me, ok := recipeMeasure(j); ok {
		v.Verdict = verdictOfMeasure(me)
	}
	switch j.Data.Kind {
	case mr.PurposeForecast:
		addForecastChart(v, j, absent)
		absent["drivers"] = "A forecast records no feature weights yet."
		absent["examples"] = "A forecast scores time steps, not rows; its chart shows them."
	case mr.PurposeSegment:
		addSegments(v, j, absent)
	default:
		var m map[string]any
		_ = json.Unmarshal(mustJSON(j.Data.Metrics), &m)
		if curve := curveOf(m["curves"]); len(curve) > 0 && v.Verdict != nil {
			v.Chart = gainsChart(curve, derefText(v.Verdict.Measure), "the full test window of the live model, as its judge recorded it")
		} else {
			absent["chart"] = "The live model's judge recorded no score curve; models trained since this release record one."
		}
		if d := judgeDrivers(m["drivers"]); d != nil {
			v.Drivers = d
		} else {
			absent["drivers"] = "The live model's judge recorded no drivers; models trained since this release record them."
		}
		if bins := chanceGroups(m["groups"]); len(bins) > 0 {
			v.Examples = groupsOf(bins, derefText(v.ForWhom))
		} else {
			absent["examples"] = "The live model's judge recorded no score groups; models trained since this release record them."
		}
	}
}

func judgeDrivers(raw any) *[]gen.Driver {
	var out []gen.Driver
	if raw == nil || json.Unmarshal(mustJSON(raw), &out) != nil || len(out) == 0 {
		return nil
	}
	return wordDrivers(&out)
}

// addForecastChart draws a forecast's backtest: actual, forecast and baseline totals per step with the forecast's
// range, from the main measure's first band.
func addForecastChart(v *gen.ModelView, j *judged, absent map[string]string) {
	var score struct {
		Bands map[string]struct {
			Path map[string][]float64 `json:"path"`
		} `json:"bands"`
	}
	main := j.Data.Main
	if json.Unmarshal(j.Data.Metrics[main], &score) != nil {
		return
	}
	_, fm, _ := readForecastJudge(mustJSON(j))
	if len(fm.Bands) == 0 {
		return
	}
	days := bandsInOrder(fm)[0].Days
	p := score.Bands[days].Path
	if len(p["actual"]) == 0 {
		absent["chart"] = "The live model's judge recorded no backtest path; models trained since this release record one."
		return
	}
	points := make([]gen.ModelForecastPoint, 0, len(p["actual"]))
	for i := range p["actual"] {
		pt := gen.ModelForecastPoint{Step: ptrOf(i + 1), Actual: at(p["actual"], i), Forecast: at(p["forecast"], i), Baseline: at(p["baseline"], i), Low: at(p["low"], i), High: at(p["high"], i)}
		points = append(points, pt)
	}
	v.Chart = &gen.ModelViewChart{Kind: optionalText("forecast"), Forecast: &points, Measure: optionalText(plain.ColumnName(main, "") + ", days " + days + " ahead"),
		Source: optionalText("the backtest of the live model, every series added up per step, as its train step recorded it")}
}

func at(xs []float64, i int) *float64 {
	if i >= len(xs) {
		return nil
	}
	return ptrOf(xs[i])
}

// addSegments draws a segment model's groups: each group's size and what sets it apart, in words.
func addSegments(v *gen.ModelView, j *judged, absent map[string]string) {
	var m struct {
		ARI    float64 `json:"ari"`
		Groups []struct {
			Rows int64    `json:"rows"`
			High []string `json:"high"`
			Low  []string `json:"low"`
		} `json:"groups"`
	}
	if json.Unmarshal(mustJSON(j.Data.Metrics), &m) != nil {
		return
	}
	state := gen.ModelViewVerdictStateNoBaseline
	v.Verdict = &gen.ModelViewVerdict{State: &state, Measure: optionalText("rows put in the same group by both halves"), Model: ptrOf(m.ARI),
		Text: optionalText(fmt.Sprintf("Both halves of the data put %.0f%% of rows in the same group. Groups have no simple rule to compare with, so this check of how stable they are is the measure.", 100*m.ARI))}
	if len(m.Groups) == 0 {
		absent["chart"] = "The live model recorded no group profiles; models trained since this release record them."
		return
	}
	var total int64
	for _, g := range m.Groups {
		total += g.Rows
	}
	segs := make([]gen.ModelSegment, 0, len(m.Groups))
	for i, g := range m.Groups {
		segs = append(segs, gen.ModelSegment{Name: optionalText(fmt.Sprintf("Group %d", i+1)), Rows: ptrOf(g.Rows), Share: ptrOf(float64(g.Rows) / float64(max(total, 1))), Profile: optionalText(profileWords(g.High, g.Low))})
	}
	v.Chart = &gen.ModelViewChart{Kind: optionalText("segments"), Segments: &segs, Source: optionalText("the group centres the live model recorded")}
}

func profileWords(high, low []string) string {
	words := func(names []string) string {
		out := make([]string, len(names))
		for i, n := range names {
			out[i] = plain.ColumnName(n, "")
		}
		return strings.Join(out, " and ")
	}
	var parts []string
	if len(high) > 0 {
		parts = append(parts, "high "+words(high))
	}
	if len(low) > 0 {
		parts = append(parts, "low "+words(low))
	}
	return strings.Join(parts, ", ")
}

// addRecipeRuns are the newest train and score runs of a recipe, with their time and cost, and the tables and job
// its newest train run recorded.
func (s *Server) addRecipeRuns(ctx context.Context, d RecipeDeps, v *gen.ModelView, rid, family string) {
	runs, err := d.Store.Runs(ctx, rid, 20)
	if err != nil {
		return
	}
	link := "/data/" + family + "/pipeline"
	for i := range runs {
		r := &runs[i]
		run := func() *gen.ModelViewRun {
			var cost float64
			for _, b := range r.Blocks {
				cost += b.CostUSD
			}
			return &gen.ModelViewRun{At: optionalText(r.StartedAt.UTC().Format(time.RFC3339)), State: optionalText(r.State), Seconds: ptrOf(r.Worked().Seconds()), CostUsd: ptrOf(cost), Link: optionalText(link)}
		}
		if _, ok := r.Blocks[mr.BlockTrain]; ok && v.Health.LastTrain == nil {
			v.Health.LastTrain = run()
			v.Lineage = runLineage(r)
		}
		if _, ok := r.Blocks[mr.BlockScore]; ok && v.Health.LastScore == nil {
			v.Health.LastScore = run()
		}
	}
}

// runLineage is what a train run read and what ran its training, as the runner recorded them.
func runLineage(r *mr.Run) *gen.ModelViewLineage {
	out := gen.ModelViewLineage{}
	seen := map[string]bool{}
	tables := []gen.ModelViewTable{}
	for _, block := range []string{mr.BlockData, mr.BlockFeatures, mr.BlockTarget, mr.BlockTrain} {
		ran := r.Blocks[block].RanOf()
		for _, t := range ran.Tables {
			if !seen[t] {
				seen[t] = true
				tables = append(tables, gen.ModelViewTable{Dataset: optionalText(t)})
			}
		}
		if block == mr.BlockTrain && ran.Resource != "" {
			out.Job = optionalText(ran.Kind + " " + ran.Resource)
		}
	}
	if len(tables) > 0 {
		out.Tables = &tables
	}
	if out.Job != nil && r.Input.RecipeVersion > 0 {
		out.Job = optionalText(fmt.Sprintf("%s, run %s of recipe version %d", *out.Job, r.RunID, r.Input.RecipeVersion))
	}
	if out.Tables == nil && out.Job == nil {
		return nil
	}
	return &out
}

// addProgramFacts reads a program model's registry versions.
func (s *Server) addProgramFacts(ctx context.Context, v *gen.ModelView, row *gen.ModelRow, absent map[string]string) {
	v.Kind = optionalText(kindRanker)
	versions, _ := s.registryVersions(ctx, row.Name)
	if len(versions) > 0 {
		v.Versions = &versions
	}
	absent["verdict"] = "A program model is judged by its value at the action budget on its program page."
}

// modelCard is the card.json a version's training stored: the page parts in the ModelView's own shape, and how the
// version was made.
type modelCard struct {
	gen.ModelView
	Purpose   string `json:"purpose"`
	InputKind string `json:"inputKind"`
	Learner   string `json:"learner"`
	Backend   string `json:"backend"`
	Split     *struct {
		Kind string `json:"kind"`
	} `json:"split"`
}

// addChampionMade fills the page from how the live version was made: its card.json first, where its training stored
// one, then the lineage its MODEL# record holds. A version made before milestone 51 has neither and keeps the parts
// read from its judge and runs.
func (s *Server) addChampionMade(ctx context.Context, d RecipeDeps, v *gen.ModelView, rid string, version int, r mr.Recipe, absent map[string]string) {
	if version == 0 {
		return
	}
	m, err := d.Store.GetModel(ctx, rid, version)
	if err != nil {
		return
	}
	addMadeLineage(v, r, &m)
	if m.CardKey == "" || d.Outputs == nil {
		return
	}
	raw, err := d.Outputs.ReadOutput(ctx, m.CardKey)
	var card modelCard
	if err != nil || json.Unmarshal(raw, &card) != nil {
		absent["chart"] = fmt.Sprintf("The card of version %d could not be read, so the page shows what its judge recorded.", version)
		return
	}
	applyCard(v, &card, version, absent)
	applyCardMade(v, &card)
}

// applyCard puts each page part the card holds on the page in place of the one read from older records. A chart of
// any kind reaches the page only with its recorded data; one without is named in absent with why.
func applyCard(v *gen.ModelView, c *modelCard, version int, absent map[string]string) {
	from := fmt.Sprintf("the card of version %d", version)
	if c.Verdict != nil {
		v.Verdict = c.Verdict
		delete(absent, "verdict")
	}
	if ch := c.Chart; ch != nil && chartPoints(ch) > 0 {
		if ch.Source == nil {
			ch.Source = optionalText(from)
		}
		v.Chart = ch
		delete(absent, "chart")
	} else if ch != nil && derefText(ch.Kind) != "none" {
		absent["chart"] = fmt.Sprintf("The %s chart on %s records no points behind it.", chartName(ch), from)
	}
	if charts := chartsWithPoints(c.Charts, from, absent); len(charts) > 0 {
		v.Charts = &charts
	}
	if c.Drivers != nil && len(*c.Drivers) > 0 {
		v.Drivers = wordDrivers(c.Drivers)
		delete(absent, "drivers")
	}
	if c.Examples != nil {
		v.Examples = c.Examples
		delete(absent, "examples")
	}
	if c.Lineage != nil {
		if c.Lineage.Split == nil && c.Split != nil {
			c.Lineage.Split = optionalText(c.Split.Kind)
		}
		v.Lineage = c.Lineage
		delete(absent, "lineage")
	}
}

// chartsWithPoints are the card's further charts that carry recorded data; the rest are named in absent.
func chartsWithPoints(in *[]gen.ModelViewChart, from string, absent map[string]string) []gen.ModelViewChart {
	if in == nil {
		return nil
	}
	var out, empty []gen.ModelViewChart
	for _, ch := range *in {
		if chartPoints(&ch) == 0 {
			empty = append(empty, ch)
			continue
		}
		if ch.Source == nil {
			ch.Source = optionalText(from)
		}
		out = append(out, ch)
	}
	if len(empty) > 0 {
		absent["charts"] = fmt.Sprintf("The %s chart on %s records no points behind it.", chartName(&empty[0]), from)
	}
	return out
}

func chartName(ch *gen.ModelViewChart) string {
	return strings.ReplaceAll(cmp.Or(derefText(ch.Kind), "unnamed"), "_", " ")
}

// applyCardMade is how the live version was made, its candidates, its gate and its cost, as its card records them.
func applyCardMade(v *gen.ModelView, c *modelCard) {
	if c.Purpose != "" || c.Learner != "" || c.Backend != "" || c.InputKind != "" {
		v.Made = &struct {
			Backend   *string `json:"backend,omitempty"`
			InputKind *string `json:"inputKind,omitempty"`
			Learner   *string `json:"learner,omitempty"`
			Purpose   *string `json:"purpose,omitempty"`
		}{Backend: optional(c.Backend), InputKind: optional(c.InputKind), Learner: optional(c.Learner), Purpose: optional(c.Purpose)}
	}
	v.Candidates, v.Gate, v.Cost = c.Candidates, c.Gate, c.Cost
}

// addMadeLineage adds what the live version's MODEL# record says it learned from: the data version and snapshot of the
// recipe's table, the split, the code and the job. A part it does not record is left as the runs recorded it.
func addMadeLineage(v *gen.ModelView, r mr.Recipe, m *mr.Model) {
	l := mr.LineageOfVersion(r, *m)
	if m.DataVersion == 0 && m.CodeVersion == "" && m.JobArn == "" {
		return
	}
	if v.Lineage == nil {
		v.Lineage = &gen.ModelViewLineage{}
	}
	if m.DataVersion > 0 {
		v.Lineage.Tables = withMadeTable(v.Lineage.Tables, l.Table, m)
	}
	setIf := func(dst **string, val string) {
		if val != mr.NotRecorded {
			*dst = optionalText(val)
		}
	}
	setIf(&v.Lineage.Split, l.Split)
	setIf(&v.Lineage.Code, l.CodeVersion)
	setIf(&v.Lineage.Job, l.JobArn)
	if m.PackageArn != "" {
		v.Lineage.Job = optionalText(strings.TrimPrefix(derefText(v.Lineage.Job)+"; its model package "+m.PackageArn, "; "))
	}
}

// withMadeTable puts the table a version learned from first, with its data version and snapshot, in place of the run's
// line for the same table.
func withMadeTable(old *[]gen.ModelViewTable, table string, m *mr.Model) *[]gen.ModelViewTable {
	t := gen.ModelViewTable{Dataset: optionalText(table), Version: ptrOf(m.DataVersion)}
	if m.SnapshotID != "" {
		t.Snapshot = optionalText(m.SnapshotID)
	}
	tables := []gen.ModelViewTable{t}
	if old != nil {
		for _, o := range *old {
			if derefText(o.Dataset) != table {
				tables = append(tables, o)
			}
		}
	}
	return &tables
}

// addRecipeHealth is the recipe model's health from the HEALTH# records its monitor block writes, the same records and
// line every other model's health reads.
func (s *Server) addRecipeHealth(ctx context.Context, v *gen.ModelView, ref string) {
	records, err := s.readHealth(ctx, ref)
	if err != nil || len(records) == 0 {
		return
	}
	l := health.LineOf(records)
	v.Health.State, v.Health.Reason = optionalText(l.State), optionalText(plain.Text(health.Words(l.Reason)))
	v.Health.Link = optionalText("/models/" + ref + "/health")
}
