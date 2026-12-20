package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const syntheticLimit = "a synthetic dataset: its label follows scripted scenarios (it has scenario columns), so a model may look better than it would on real data"

var generatorColumns = []string{"scenario", "scenario_id", "is_probe", "origin", "episode"}

// outcomeCard reads the card of one label or spec outcome: the accepted run when a person accepted it, else the first model of this version.
func (s *Server) outcomeCard(ctx context.Context, f home.Family, name, table, predicts string) (*gen.OutcomeCard, string, error) {
	st, accepted, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, f.ID, name)
	if err != nil {
		return nil, "", err
	}
	version := f.Table(table).Version
	sk := brain.FirstKey(name, version)
	c := st.Latest
	if !accepted || c == nil {
		if c, err = brain.ReadCard(ctx, s.deps.Home.Blobs, f.ID, sk); err != nil || c == nil {
			return nil, "", err
		}
	} else {
		sk = brain.OutcomePrefix + name
	}
	app := ""
	if accepted {
		c, app = championCard(st, c)
	}
	out := convertCard(c, predicts)
	out.Accepted = &accepted
	out.ChampionApp = optionalText(app)
	markLabelDrivers(&out, st.Spec)
	plainDrivers(out.Drivers)
	if err := s.addCost(ctx, f.ID, sk, &out); err != nil {
		return nil, "", err
	}
	if !accepted && c.State == "refused" {
		out.AcceptBlocked = acceptBlocked(c)
	}
	if len(st.Scores) > 0 && (c.State != "failed" || len(st.Champion) > 0) {
		out.Scores = convertScores(st.Scores)
	}
	return &out, stateOf(st, c, accepted), nil
}

// championCard shows a champion an app's stage made with the champion's own numbers and drivers, not the
// default run's that the person accepted; it returns the app's id.
func championCard(st brain.OutcomeState, c *brain.OutcomeCard) (card *brain.OutcomeCard, app string) {
	var champ struct {
		brain.OutcomeCard
		Stage *brain.Slot `json:"stage"`
	}
	if c == nil || json.Unmarshal(st.Champion, &champ) != nil || champ.Stage == nil || champ.Stage.App == "" {
		return c, ""
	}
	out := *c
	out.Drivers, out.Judge, out.Features = champ.Drivers, champ.Judge, champ.Features
	if champ.Rule != "" {
		out.Rule = champ.Rule
	}
	if len(champ.Counts) > 0 {
		out.Counts, out.Cuts = champ.Counts, champ.Cuts
	}
	return &out, champ.Stage.App
}

// markLabelDrivers flags each driver read from a column the outcome's condition is built from, such as
// fare_amount for tip_amount >= 0.2 * fare_amount: it follows from the definition, so it explains nothing.
func markLabelDrivers(out *gen.OutcomeCard, raw json.RawMessage) {
	var spec brain.Spec
	if out.Drivers == nil || json.Unmarshal(raw, &spec) != nil || spec.Label.Condition == "" {
		return
	}
	words := map[string]bool{}
	for _, w := range conditionWord.FindAllString(spec.Label.Condition, -1) {
		words[w] = true
	}
	for i := range *out.Drivers {
		d := &(*out.Drivers)[i]
		if _, col, ok := strings.Cut(d.Feature, "_"); ok && words[col] {
			yes := true
			d.FromLabel = &yes
		}
	}
}

// plainDrivers writes each driver label that is a raw column name in words: store_and_fwd_flag reads store and fwd flag.
func plainDrivers(drivers *[]gen.Driver) {
	if drivers == nil {
		return
	}
	for i := range *drivers {
		d := &(*drivers)[i]
		if rawName.MatchString(d.Label) {
			d.Label = strings.ReplaceAll(d.Label, "_", " ")
		}
	}
}

var rawName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)+$`)

var conditionWord = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func (s *Server) addCost(ctx context.Context, id, sk string, out *gen.OutcomeCard) error {
	reader, ok := s.deps.Home.Blobs.(interface {
		BlobCost(ctx context.Context, pk, sk string) (float64, float64, error)
	})
	if !ok {
		return nil
	}
	estimate, actual, err := reader.BlobCost(ctx, brain.Key(id), sk)
	if err != nil {
		return err
	}
	if estimate > 0 && out.EstimateUsd == nil {
		out.EstimateUsd = &estimate
	}
	if actual > 0 {
		out.CostUsd = &actual
	}
	return nil
}

// acceptBlocked is why Accept would not learn: only a positive bar refusal disables it; a cap refusal lets Accept start the gated run.
func acceptBlocked(c *brain.OutcomeCard) *string {
	if c.State == "refused" && c.Counts != nil {
		return optionalText(c.Reason)
	}
	return nil
}

func stateOf(st brain.OutcomeState, c *brain.OutcomeCard, accepted bool) string {
	switch {
	case !accepted:
		return "suggested"
	case c != nil && c.State == "running":
		return "training"
	case len(st.Champion) > 0:
		return "champion"
	}
	return "rejected"
}

func convertCard(c *brain.OutcomeCard, predicts string) gen.OutcomeCard {
	out := gen.OutcomeCard{State: c.State, Mode: cmpText(c.Mode == "", brain.ModeFirst, c.Mode), Reason: optionalText(c.Reason), Predicts: optionalText(predicts),
		Rule: optionalText(c.Rule), Leakage: &c.Leakage, Windows: convertWindows(c), TrainedAt: parseBuiltAt(c.TrainedAt)}
	if c.CapUSD > 0 || c.Mode == brain.ModeFirst {
		limit := cmp.Or(c.CapUSD, brain.FirstCapUSD)
		out.CapUsd = &limit
	}
	if c.Estimate > 0 {
		out.EstimateUsd = &c.Estimate
	}
	if c.Seconds > 0 {
		out.Seconds = &c.Seconds
	}
	if c.TestRows > 0 {
		out.TestRows = &c.TestRows
	}
	fillJudge(&out, c.Judge)
	flagTooGood(&out, c)
	fillSample(&out, c)
	drivers := make([]gen.Driver, 0, len(c.Drivers))
	for _, d := range c.Drivers {
		drivers = append(drivers, gen.Driver{Feature: d.Feature, Label: d.Label, Weight: d.Weight, Direction: optionalText(d.Direction)})
	}
	out.Drivers = &drivers
	suspected := make([]gen.SuspectedFeature, 0, len(c.Suspected))
	for _, x := range c.Suspected {
		auc, _ := x["auc"].(float64)
		name, _ := x["feature"].(string)
		suspected = append(suspected, gen.SuspectedFeature{Auc: auc, Feature: name})
	}
	out.Suspected = &suspected
	limits := listLimits(c)
	out.Limits = &limits
	return out
}

func listLimits(c *brain.OutcomeCard) []string {
	limits := []string{"outcome models are left out of the 40c slices and the 40d memos in 44: both read shop columns"}
	if slices.ContainsFunc(c.Leakage, func(col string) bool { return slices.Contains(generatorColumns, col) }) {
		limits = append(limits, syntheticLimit)
	}
	switch {
	case isClock(c.Cuts):
		limits = append([]string{"trained on rows before " + epochDay(c.Cuts[0]) + "; calibrated up to " + epochDay(c.Cuts[1])}, limits...)
	case len(c.Cuts) == 2:
		limits = append([]string{fmt.Sprintf("the time column is a count, not a date: train before %g, calibration from %g to %g, test from %g",
			c.Cuts[0], c.Cuts[0], c.Cuts[1], c.Cuts[1])}, limits...)
	}
	return limits
}

// TooGoodAUC is the test AUC at which a model is a leak until shown otherwise.
const TooGoodAUC = 0.99

const tooGood = "too good to be true: an AUC of 0.99 or more means a feature likely gives the label away, check for leaks"

// flagTooGood fails a stored card whose test AUC is TooGoodAUC or more, as the brain job now does.
func flagTooGood(out *gen.OutcomeCard, c *brain.OutcomeCard) {
	if out.Auc == nil || *out.Auc < TooGoodAUC || c.State != "passed" {
		return
	}
	no := false
	out.State, out.Passed = "failed", &no
	out.Reason = optionalText(fmt.Sprintf("AUC %.3f is %s", *out.Auc, tooGood))
	if out.Failed != nil && !slices.Contains(*out.Failed, tooGood) {
		*out.Failed = append(*out.Failed, tooGood)
	}
}

func fillSample(out *gen.OutcomeCard, c *brain.OutcomeCard) {
	if len(c.Features) > 0 {
		n := len(c.Features)
		out.Features = &n
	}
	var kept, full int64
	for w, n := range c.Sample {
		kept += n
		full += int64(c.Counts[w]["positives"] + c.Counts[w]["negatives"])
	}
	if kept > 0 {
		out.Examples = &kept
	}
	if full > 0 {
		share := float64(kept) / float64(full)
		out.SampleShare = &share
	}
}

var judgeFields = map[string]func(*gen.OutcomeCard, *float64){
	"pr_auc": func(o *gen.OutcomeCard, v *float64) { o.PrAuc = v }, "rule_pr_auc": func(o *gen.OutcomeCard, v *float64) { o.RulePrAuc = v },
	"pr_auc_low": func(o *gen.OutcomeCard, v *float64) { o.PrAucGapLow = v }, "pr_auc_high": func(o *gen.OutcomeCard, v *float64) { o.PrAucGapHigh = v },
	"recall_at_budget": func(o *gen.OutcomeCard, v *float64) { o.Recall = v }, "rule_recall_at_budget": func(o *gen.OutcomeCard, v *float64) { o.RuleRecall = v },
	"recall_low": func(o *gen.OutcomeCard, v *float64) { o.RecallGapLow = v }, "recall_high": func(o *gen.OutcomeCard, v *float64) { o.RecallGapHigh = v },
	"auc": func(o *gen.OutcomeCard, v *float64) { o.Auc = v }, "rule_auc": func(o *gen.OutcomeCard, v *float64) { o.RuleAuc = v },
	"auc_low": func(o *gen.OutcomeCard, v *float64) { o.AucGapLow = v }, "auc_high": func(o *gen.OutcomeCard, v *float64) { o.AucGapHigh = v },
	"gain_at_top": func(o *gen.OutcomeCard, v *float64) { o.GainAtTop = v }, "calibration": func(o *gen.OutcomeCard, v *float64) { o.Calibration = v },
	"brier_skill": func(o *gen.OutcomeCard, v *float64) { o.BrierSkill = v }, "brier_skill_low": func(o *gen.OutcomeCard, v *float64) { o.BrierSkillLow = v },
	"base_rate": func(o *gen.OutcomeCard, v *float64) { o.BaseRate = v },
}

func fillJudge(out *gen.OutcomeCard, j map[string]any) {
	if j == nil {
		return
	}
	for k, set := range judgeFields {
		if v, ok := j[k].(float64); ok {
			set(out, &v)
		}
	}
	budget := 0.005
	out.Budget = &budget
	if v, ok := j["rare"].(bool); ok {
		out.Rare = &v
	}
	if v, ok := j["passed"].(bool); ok {
		out.Passed = &v
	}
	failed := []string{}
	if raw, ok := j["failed"].([]any); ok {
		for _, f := range raw {
			if t, ok := f.(string); ok {
				failed = append(failed, t)
			}
		}
	}
	out.Failed = &failed
}

func convertWindows(c *brain.OutcomeCard) *[]gen.OutcomeWindow {
	out := []gen.OutcomeWindow{}
	bounds := map[string][2]float64{}
	if isClock(c.Cuts) {
		bounds = map[string][2]float64{"train": {0, c.Cuts[0]}, "calibration": {c.Cuts[0], c.Cuts[1]}, "test": {c.Cuts[1], 0}}
	}
	for _, w := range []string{"train", "calibration", "test"} {
		n, ok := c.Counts[w]
		if !ok {
			continue
		}
		win := gen.OutcomeWindow{Window: w, Positives: int64(n["positives"]), Negatives: int64(n["negatives"])}
		if b := bounds[w]; b[0] > 0 {
			win.From = epochTime(b[0])
		}
		if b := bounds[w]; b[1] > 0 {
			win.To = epochTime(b[1])
		}
		win.Span = optionalText(windowSpan(c, w))
		out = append(out, win)
	}
	return &out
}

// windowSpan says a window in words: its dates, or its steps with the days they cover when a step is one hour.
func windowSpan(c *brain.OutcomeCard, w string) string {
	if len(c.Cuts) != 2 {
		return ""
	}
	a, b := c.Cuts[0], c.Cuts[1]
	if isClock(c.Cuts) {
		return map[string]string{"train": "before " + epochDay(a), "calibration": epochDay(a) + " to " + epochDay(b), "test": "from " + epochDay(b)}[w]
	}
	unit, hourly := "steps", stepHours(c)
	day := func(v float64) string { return strconv.Itoa(int(v-1)/24 + 1) }
	switch {
	case w == "train" && hourly:
		return fmt.Sprintf("%s before %g (days 1 to %s)", unit, a, day(a-1))
	case w == "calibration" && hourly:
		return fmt.Sprintf("%s %g to %g (days %s to %s)", unit, a, b-1, day(a), day(b-1))
	case w == "test" && hourly:
		return fmt.Sprintf("%s from %g (day %s on)", unit, b, day(b))
	}
	return map[string]string{"train": fmt.Sprintf("%s before %g", unit, a), "calibration": fmt.Sprintf("%s %g to %g", unit, a, b-1), "test": fmt.Sprintf("%s from %g", unit, b)}[w]
}

// stepHours says whether the outcome's time column is a step count where one step is one hour, as PaySim's step is.
func stepHours(c *brain.OutcomeCard) bool {
	var spec struct {
		Entity struct {
			Time string `json:"time"`
		} `json:"entity"`
	}
	if len(c.Spec) == 0 || json.Unmarshal(c.Spec, &spec) != nil {
		return false
	}
	return strings.EqualFold(spec.Entity.Time, "step")
}

// isClock says whether the cuts are epoch seconds after 1973, so they read as dates; a step count does not.
func isClock(cuts []float64) bool { return len(cuts) == 2 && cuts[0] > 1e8 }

func epochTime(v float64) *time.Time {
	t := time.Unix(int64(v), 0).UTC()
	return &t
}

func epochDay(v float64) string { return time.Unix(int64(v), 0).UTC().Format("2 Jan 2006") }

func convertScores(raw json.RawMessage) *gen.OutcomeScores {
	var in struct {
		Table       string `json:"table"`
		Scored      int64  `json:"scored"`
		Alerts      int64  `json:"alerts"`
		DataVersion int    `json:"dataVersion"`
		ScoredAt    string `json:"scoredAt"`
		Drift       struct {
			State     string   `json:"state"`
			ChancePsi *float64 `json:"chancePsi"`
		} `json:"drift"`
	}
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	return &gen.OutcomeScores{Alerts: &in.Alerts, ChancePsi: in.Drift.ChancePsi, DataVersion: &in.DataVersion, Drift: optionalText(in.Drift.State),
		ScoredAt: parseBuiltAt(in.ScoredAt), Scored: &in.Scored, Table: optionalText(in.Table)}
}

func describeSpec(name string, spec json.RawMessage) string {
	var s brain.Spec
	if json.Unmarshal(spec, &s) != nil {
		return name
	}
	if s.Population != "" {
		return fmt.Sprintf("%s on the rows where %s", s.Label.Condition, s.Population)
	}
	return s.Label.Condition
}
