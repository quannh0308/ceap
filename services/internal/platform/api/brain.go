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

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

var ErrBrainJobMissing = errors.New("this stage has no brain job")

type loopStep = struct {
	At    *time.Time `json:"at,omitempty"`
	Label string     `json:"label"`
	Note  *string    `json:"note,omitempty"`
	State string     `json:"state"`
	Step  string     `json:"step"`
}

func (s *Server) GetDataBrain(ctx context.Context, req gen.GetDataBrainRequestObject) (gen.GetDataBrainResponseObject, error) {
	f, stored, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	x, err := s.collectFacts(ctx, f, stored)
	if err != nil {
		return nil, err
	}
	out, err := s.readBrain(ctx, f, home.SuggestActions(x), stored.MinedAt)
	if err != nil {
		return nil, err
	}
	s.addModelActions(ctx, f, &out)
	return gen.GetDataBrain200JSONResponse(out), nil
}

// addModelActions says on each model what its scores feed: the business action that reads them, or "no action uses
// these scores" with the reason, and the alert budget its alert count came from. A run that cannot be read adds
// nothing.
func (s *Server) addModelActions(ctx context.Context, f home.Family, out *gen.DataBrain) {
	if s.deps.Home.Blobs == nil || len(out.Models) == 0 {
		return
	}
	qs, p, reason, err := s.familyAsked(ctx, f)
	if err != nil || reason != "" {
		return
	}
	ask := checkAsk(f, p)
	by := cube.ModelActions(qs, cube.BusinessActions(qs, ask), ask)
	for i := range out.Models {
		m := &out.Models[i]
		a, ok := by[m.Name]
		if !ok {
			continue
		}
		g := gen.ModelAction{Model: a.Model, Text: a.Text, Feeds: optionalText(a.Feeds), FeedsId: optionalText(a.FeedsID), Weak: optionalText(a.Weak)}
		if c := m.Card; c != nil && c.Scores != nil && c.Scores.Alerts != nil && c.Scores.Scored != nil && *c.Scores.Scored > 0 {
			g.Budget = optionalText(alertBudget(*c.Scores.Alerts, *c.Scores.Scored, a.Feeds))
		}
		m.Action = &g
	}
}

// alertBudget says an alert count with the share of scored rows it is, the budget it came from, and what it feeds.
func alertBudget(alerts, scored int64, feeds string) string {
	text := fmt.Sprintf("%s alerts: the top %.1f%% of %s scored rows, the alert budget of the scoring run.", home.FormatCount(alerts), 100*float64(alerts)/float64(scored), home.FormatCount(scored))
	if feeds == "" {
		return text + " No action reads them."
	}
	return text + fmt.Sprintf(" They feed %q.", feeds)
}

func (s *Server) StartBrainLearning(ctx context.Context, req gen.StartBrainLearningRequestObject) (gen.StartBrainLearningResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil || s.deps.Home.Learn == nil {
		return nil, ErrBrainJobMissing
	}
	if req.Body != nil {
		err = s.learnInput(ctx, f, *req.Body)
	} else {
		err = s.learnFamily(ctx, f, false)
	}
	if err != nil {
		return nil, err
	}
	f, stored, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	x, err := s.collectFacts(ctx, f, stored)
	if err != nil {
		return nil, err
	}
	out, err := s.readBrain(ctx, f, home.SuggestActions(x), stored.MinedAt)
	return gen.StartBrainLearning200JSONResponse(out), err
}

func (s *Server) learnInput(ctx context.Context, f home.Family, in gen.OutcomeSpecInput) error {
	spec, reason := brain.InputSpec(f, brain.SpecRequest{Name: in.Name, Table: in.Table, Condition: in.Condition, Population: derefText(in.Population),
		Leakage: derefStrings(in.Leakage), History: derefText(in.HistoryKey), Rule: derefText(in.RuleColumn)})
	if reason != "" {
		return &dataset.FieldError{Field: "body", Reason: "CEAP will not learn " + in.Name + ": " + reason}
	}
	rows := f.Table(in.Table).Rows
	return brain.LearnSpec(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, f.ID, spec, rows, positivesOf(f, spec.Name, rows), s.deps.Now().UTC())
}

// learnFamily starts the shop plan and every accepted outcome; weekly runs add the remedy plan and judge each challenger.
func (s *Server) learnFamily(ctx context.Context, f home.Family, weekly bool) error {
	p, err := s.planFor(ctx, f)
	if err != nil {
		return err
	}
	started, err := s.relearnAccepted(ctx, f)
	if err == nil && started == 0 {
		started, err = s.learnTip(ctx, f)
	}
	if err != nil || len(p.Supported()) == 0 {
		if err == nil && started == 0 {
			err = &dataset.FieldError{Field: "id", Reason: "the family has no outcome to learn: " + missingRoles(p)}
		}
		return err
	}
	if weekly {
		if err := s.addRemedy(ctx, &p); err != nil {
			return err
		}
	}
	_, err = brain.StartLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, p, familyRows(f), s.deps.Now().UTC())
	return err
}

// learnTip starts the tip outcome on a taxi family that learns nothing yet, the same rule for every taxi family.
func (s *Server) learnTip(ctx context.Context, f home.Family) (int, error) {
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return 0, err
	}
	tip, ok := cube.FindTipSpec(p, f.Table(p.Dataset))
	if !ok {
		return 0, nil
	}
	in := gen.OutcomeSpecInput{Name: cube.TipOutcome, Table: tip.Table, Condition: tip.Condition, Population: &tip.Population, Leakage: &tip.Leakage}
	if tip.Rule != "" {
		in.RuleColumn = &tip.Rule
	}
	return 1, s.learnInput(ctx, f, in)
}

// relearnAccepted starts the gated run of every accepted outcome on the newest version of its table.
func (s *Server) relearnAccepted(ctx context.Context, f home.Family) (int, error) {
	names, err := brain.ListOutcomes(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return 0, err
	}
	started := 0
	for _, name := range names {
		st, ok, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, f.ID, name)
		if err != nil {
			return started, err
		}
		var spec brain.Spec
		if !ok || json.Unmarshal(st.Spec, &spec) != nil {
			continue
		}
		t := f.Table(spec.Label.Table)
		spec.Label.Version = t.Version
		spec.AddLeakage(labelLeakage(f, name))
		if err := brain.LearnSpec(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, f.ID, spec, t.Rows, positivesOf(f, name, t.Rows), s.deps.Now().UTC()); err != nil {
			return started, err
		}
		started++
	}
	return started, nil
}

// labelLeakage is the leakage the miner now finds for a label outcome, so a stored spec drops a column found later.
func labelLeakage(f home.Family, name string) []string {
	for i := range f.Labels {
		if l := &f.Labels[i]; "label-"+l.Dataset+"-"+l.Column == name {
			return brain.LabelSpec(f, *l).Leakage
		}
	}
	return nil
}

// positivesOf is a label outcome's positive count; a named spec sizes for the largest sample, as its positives are not counted yet.
func positivesOf(f home.Family, name string, rows int64) int64 {
	for i := range f.Labels {
		if l := &f.Labels[i]; "label-"+l.Dataset+"-"+l.Column == name {
			return l.Positives
		}
	}
	return rows
}

// LearnBrains relearns every family that learned before; the weekly schedule calls it.
func (s *Server) LearnBrains(ctx context.Context) error {
	if s.deps.Home.Blobs == nil || s.deps.Home.Learn == nil {
		return nil
	}
	ids, err := brain.ReadIndex(ctx, s.deps.Home.Blobs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		f, _, err := s.loadFamily(ctx, id)
		if err != nil {
			slog.WarnContext(ctx, "weekly learn skipped a family", "dataset", id, "error", err)
			continue
		}
		if err := s.learnFamily(ctx, f, true); err != nil {
			slog.WarnContext(ctx, "weekly learn of a family did not start", "dataset", id, "error", err)
		}
	}
	return nil
}

// refreshBrain runs after each settled version: the shop relearn, a capped first model per label, and the champions' scoring.
func (s *Server) refreshBrain(ctx context.Context, f home.Family) error {
	if s.deps.Home.Blobs == nil || s.deps.Home.Learn == nil {
		return nil
	}
	p, err := s.planFor(ctx, f)
	if err != nil {
		return err
	}
	if err := s.addRemedy(ctx, &p); err != nil {
		return err
	}
	if _, err := brain.RefreshLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Learn, p, familyRows(f), s.deps.Now().UTC()); err != nil {
		return err
	}
	if err := s.startFirstModels(ctx, f); err != nil {
		return err
	}
	return s.scoreChampions(ctx, f)
}

func (s *Server) startFirstModels(ctx context.Context, f home.Family) error {
	claim, ok := s.deps.Home.Blobs.(brain.Claimer)
	if !ok || len(f.Labels) == 0 {
		return nil
	}
	on, err := s.autoTrainOn(ctx, f.ID)
	if err != nil {
		return err
	}
	mode := brain.ModeFirst
	if !on {
		mode = brain.ModeCount
	}
	for i := range f.Labels {
		started, err := brain.StartFirst(ctx, claim, s.deps.Home.Learn, f, f.Labels[i], mode, s.deps.Now().UTC())
		if err != nil {
			return err
		}
		if started {
			s.beginStep(ctx, familyVersions(f), timeline.StepModel, triggerOf(ctx))
		}
	}
	return nil
}

func (s *Server) autoTrainOn(ctx context.Context, id string) (bool, error) {
	if s.deps.Org == nil || s.deps.Org.Records == nil {
		return true, nil
	}
	return s.deps.Org.AutoTrainOf(ctx, "dataset", id)
}

// scoreChampions starts the gated score of every accepted outcome whose champion has not scored the newest version.
func (s *Server) scoreChampions(ctx context.Context, f home.Family) error {
	claim, ok := s.deps.Home.Blobs.(brain.Claimer)
	if !ok {
		return nil
	}
	names, err := brain.ListOutcomes(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := brain.StartScore(ctx, s.deps.Home.Blobs, claim, s.deps.Home.Learn, f, name, s.deps.Now().UTC()); err != nil {
			return err
		}
		if _, err := brain.RelearnOnDrift(ctx, s.deps.Home.Blobs, claim, s.deps.Home.Learn, f, name, s.deps.Now().UTC()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) readBrain(ctx context.Context, f home.Family, actions []home.Action, minedAt time.Time) (gen.DataBrain, error) {
	p, err := s.planFor(ctx, f)
	if err != nil {
		return gen.DataBrain{}, err
	}
	out := gen.DataBrain{Id: f.ID, State: brain.StateUnavailable, Models: []gen.LearnedModel{}}
	var st brain.State
	var rollup home.Rollup
	if s.deps.Home.Blobs != nil {
		var err error
		if st, _, err = brain.ReadState(ctx, s.deps.Home.Blobs, f.ID); err != nil {
			return gen.DataBrain{}, err
		}
		if rollup, _, err = home.ReadRollup(ctx, s.deps.Home.Blobs, f.ID); err != nil {
			return gen.DataBrain{}, err
		}
	}
	names, err := brain.ListOutcomes(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return gen.DataBrain{}, err
	}
	out.State, out.Reason = brainStatus(f, p, st, names, out.State)
	if out.Models, err = s.listModels(ctx, f, p, st, actions, names); err != nil {
		return gen.DataBrain{}, err
	}
	if err := s.markAppStates(ctx, f, out.Models); err != nil {
		return gen.DataBrain{}, err
	}
	if out.State == brain.StateNotSetUp {
		out.Reason = notSetUpReason(out.Models, out.Reason)
	}
	out.Loop = buildLoop(rollup, st, actions)
	markNoticed(out.Loop, minedAt)
	markOutcomeModels(out.Loop, out.Models)
	return out, nil
}

// brainStatus is the family's learning state and its reason before any model is read.
func brainStatus(f home.Family, p brain.Plan, st brain.State, names []string, state string) (status string, reason *string) {
	switch {
	case len(p.Supported()) == 0 && len(names) == 0 && len(f.Labels) == 0:
		return state, optionalText("the family has no outcome to learn: " + missingRoles(p))
	case st.Status != "":
		return st.Status, nil
	}
	return brain.StateNotSetUp, optionalText(fmt.Sprintf("not learned yet; one run costs about %.2f USD", brain.EstimateCost(familyRows(f))))
}

// notSetUpReason drops the family-wide cost guess once an outcome has a run of its own: a refused run says why, and
// any other run quotes its own cost on its card.
func notSetUpReason(models []gen.LearnedModel, guess *string) *string {
	for i := range models {
		if c := models[i].Card; c != nil && c.State == "refused" {
			reason := derefText(c.Reason)
			return optionalText(strings.Replace(home.RefusedWords(reason), "Refused", "refused", 1) + "; " + reason)
		}
	}
	for i := range models {
		if models[i].Card != nil {
			return nil
		}
	}
	return guess
}

// listModels is one entry per plan outcome, then one per accepted spec outcome the plan does not name.
func (s *Server) listModels(ctx context.Context, f home.Family, p brain.Plan, st brain.State, actions []home.Action, names []string) ([]gen.LearnedModel, error) {
	out, seen := []gen.LearnedModel{}, map[string]bool{}
	for oi := range p.Outcomes {
		o := p.Outcomes[oi]
		lm := countLabels(f, describeModel(o, st))
		for i := range st.Models {
			if st.Models[i].Name == o.Name && st.Models[i].Version > 0 {
				lm.Use, lm.ActionIds = useOf(&st.Models[i], actions)
			}
		}
		if err := s.addLabelCard(ctx, f, o, &lm); err != nil {
			return nil, err
		}
		seen[o.Name] = true
		out = append(out, lm)
	}
	for _, name := range names {
		if seen[name] {
			continue
		}
		lm, err := s.specModel(ctx, f, name)
		if err != nil {
			return nil, err
		}
		markUnread(&lm, actions)
		out = append(out, lm)
	}
	return out, s.addSlots(ctx, f, out)
}

// markUnread gives a spec champion no action reads the use "not used", so no page counts it as in use; a weak one
// says it is for ranking only.
func markUnread(lm *gen.LearnedModel, actions []home.Action) {
	if lm.State != "champion" || lm.Use != nil {
		return
	}
	for i := range actions {
		if strings.Contains(actions[i].Why, lm.Name) {
			return
		}
	}
	text := "Not used: no action reads its scores yet."
	if lm.Card != nil && lm.Card.Auc != nil && *lm.Card.Auc < cube.WeakAUC {
		text = fmt.Sprintf("Not used: no action reads its scores yet, and it is weak (AUC %.2f), so it is for ranking only.", *lm.Card.Auc)
	}
	lm.Use = &gen.ModelUse{State: brain.UseNone, Text: text}
}

// addLabelCard puts a label outcome's first model or accepted run on its brain entry.
func (s *Server) addLabelCard(ctx context.Context, f home.Family, o brain.Outcome, lm *gen.LearnedModel) error {
	if s.deps.Home.Blobs == nil || o.Pack == nil || o.Pack.Via != brain.ViaLabel {
		return nil
	}
	for i := range f.Labels {
		l := f.Labels[i]
		if "label-"+l.Dataset+"-"+l.Column != o.Name {
			continue
		}
		lm.Positives, lm.Examples = l.Positives, l.Rows
		card, state, err := s.outcomeCard(ctx, f, o.Name, l.Dataset, home.LabelPredicts(f, l))
		if err != nil || card == nil {
			return err
		}
		lm.Card, lm.State = card, state
		if words := home.FirstModelWords(card.State); state == "suggested" && words != "" {
			lm.Reason = optionalText(words + " A full run waits for a person to accept it.")
		}
	}
	return nil
}

// specModel is the brain entry of an outcome a person named by spec, such as a tip outcome on card-paid trips.
func (s *Server) specModel(ctx context.Context, f home.Family, name string) (gen.LearnedModel, error) {
	st, _, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, f.ID, name)
	if err != nil {
		return gen.LearnedModel{}, err
	}
	var spec brain.Spec
	if err := json.Unmarshal(st.Spec, &spec); err != nil {
		return gen.LearnedModel{}, fmt.Errorf("decode the spec of %s: %w", name, err)
	}
	t := f.Table(spec.Label.Table)
	lm := gen.LearnedModel{Name: name, Outcome: describeSpec(name, st.Spec), Entity: f.Noun(t.Dataset), State: "training"}
	card, state, err := s.outcomeCard(ctx, f, name, t.Dataset, describeSpec(name, st.Spec))
	if err != nil || card == nil {
		return lm, err
	}
	if spec.Population != "" {
		card.Population = &spec.Population
	}
	lm.Card, lm.State = card, state
	lm.Positives, lm.Examples = countWindows(card)
	return lm, nil
}

// countWindows is a spec outcome's label count: its label is derived and may hold a row filter, so only the
// windows the brain counted on the rows it kept say how many examples have the outcome.
func countWindows(card *gen.OutcomeCard) (positives, examples int64) {
	if card.Windows == nil {
		return 0, 0
	}
	for _, w := range *card.Windows {
		positives += w.Positives
		examples += w.Positives + w.Negatives
	}
	return positives, examples
}

func describeModel(o brain.Outcome, st brain.State) gen.LearnedModel {
	m := gen.LearnedModel{Name: o.Name, Outcome: o.Label, Entity: o.Entity, State: "no_labels", RuleLabel: optionalText(o.Rule), OutcomeNoun: optionalText(o.Noun)}
	switch p := o.Pack; {
	case p != nil && p.Via == packs.ViaRefused:
		m.State, m.Reason = "refused", optionalText(p.Reason)
		return m
	case p != nil && p.Via == brain.ViaLabel:
		m.State, m.Reason = "suggested", optionalText(p.Reason)
		return m
	case p != nil && p.Via == packs.ViaApp:
		m.State, m.Reason = "by_app", optionalText(p.Reason)
		return m
	case p != nil:
		m.Reason = optionalText(p.Reason)
		return m
	case o.Missing != "":
		m.Reason = optionalText("needs " + o.Missing)
		return m
	}
	m.Reason = optionalText("not learned yet")
	for i := range st.Models {
		if st.Models[i].Name == o.Name {
			fillModel(&m, &st.Models[i])
		}
	}
	if st.Status == brain.StateLearning {
		m.State = "training"
	}
	return m
}

// markAppStates words each app outcome's card as the data home does: stopped when its model failed, else learned
// by the app once it is installed.
func (s *Server) markAppStates(ctx context.Context, f home.Family, models []gen.LearnedModel) error {
	if err := s.markStoppedApps(ctx, f, models); err != nil {
		return err
	}
	return s.markInstalledApps(ctx, f, models)
}

// markInstalledApps words the app card of each outcome whose app is installed as the app learning it now, as the
// data home does, so the Learned card and the Summary say one state.
func (s *Server) markInstalledApps(ctx context.Context, f home.Family, models []gen.LearnedModel) error {
	installed, err := s.listInstalled(ctx)
	if err != nil || len(installed) == 0 {
		return err
	}
	answers := home.Answers(f)
	before := slices.Clone(answers)
	home.MarkInstalled(answers, installed)
	for i := range models {
		m := &models[i]
		for j := range answers {
			if answers[j].Name == m.Name && answers[j].Reason != before[j].Reason && strings.Contains(derefText(m.Reason), before[j].Reason) {
				m.Reason = optionalText(strings.Replace(derefText(m.Reason), before[j].Reason, answers[j].Reason, 1))
			}
		}
	}
	return nil
}

// markStoppedApps words the app card of each outcome whose model failed its checks as stopped, as the data home does.
func (s *Server) markStoppedApps(ctx context.Context, f home.Family, models []gen.LearnedModel) error {
	b, err := s.readBrainFacts(ctx, f.ID)
	failed := b.failed
	if err != nil || len(failed) == 0 {
		return err
	}
	answers := home.Answers(f)
	before := slices.Clone(answers)
	home.MarkStopped(answers, failed)
	for i := range models {
		m := &models[i]
		for j := range answers {
			if answers[j].Name == m.Name && answers[j].Reason != before[j].Reason && strings.Contains(derefText(m.Reason), before[j].Reason) {
				m.Reason = optionalText(strings.Replace(derefText(m.Reason), before[j].Reason, answers[j].Reason, 1))
			}
		}
	}
	return nil
}

func countLabels(f home.Family, m gen.LearnedModel) gen.LearnedModel {
	if m.State == "refused" {
		return countRefused(f, m)
	}
	if m.State != "by_app" {
		return m
	}
	answers := home.Answers(f)
	for i := range answers {
		a := &answers[i]
		if n, rows, ok := home.CountLabels(f.Table(a.Dataset), a.Flag); ok && a.Name == m.Name {
			m.Positives, m.Examples = n, rows
		}
	}
	return m
}

// countRefused adds the counts a refused pack outcome rests on: the rows of its table and each value of its status column.
func countRefused(f home.Family, m gen.LearnedModel) gen.LearnedModel {
	answers := home.Answers(f)
	for i := range answers {
		a := &answers[i]
		t := f.Table(a.Dataset)
		if a.Name != m.Name || t.Rows == 0 {
			continue
		}
		m.Examples = t.Rows
		text := fmt.Sprintf(" Counts: %s in the %s table", home.CountOf(t.Rows, f.Noun(t.Dataset)), strings.ReplaceAll(t.Dataset, "_", " "))
		if c, ok := t.Column("status"); ok && len(c.TopValues) > 0 && len(c.TopValues) <= 10 {
			values := slices.Clone(c.TopValues)
			slices.SortFunc(values, func(x, y dataset.TopValue) int { return strings.Compare(x.Value, y.Value) })
			parts := make([]string, 0, len(values))
			for _, v := range values {
				parts = append(parts, fmt.Sprintf("%s %s", v.Value, home.FormatCount(v.Count)))
			}
			text += "; status " + strings.Join(parts, ", ")
		}
		m.Reason = optionalText(derefText(m.Reason) + text + ".")
	}
	return m
}

func markNoticed(loop []loopStep, minedAt time.Time) {
	if minedAt.IsZero() || len(loop) == 0 || loop[0].State == "done" {
		return
	}
	loop[0].State, loop[0].At = "done", &minedAt
}

func fillModel(m *gen.LearnedModel, got *brain.Model) {
	m.State, m.Reason, m.Examples, m.Positives = got.State, optionalText(got.Reason), got.Examples, got.Positives
	m.Auc, m.RuleAuc, m.GainAtTop, m.Calibration = got.AUC, got.RuleAUC, got.GainAtTop, got.Calibration
	m.TrainedAt = parseBuiltAt(got.TrainedAt)
	if got.Version > 0 {
		m.Version = &got.Version
	}
	drivers := make([]gen.Driver, 0, len(got.Drivers))
	for _, d := range got.Drivers {
		drivers = append(drivers, gen.Driver{Feature: d.Feature, Label: d.Label, Weight: d.Weight, Direction: optionalText(d.Direction)})
	}
	plainDrivers(&drivers)
	m.Drivers = &drivers
	m.Decider = optionalText(brain.DeciderOf(got))
	m.Recipe, m.Trust = decodeAs[gen.Recipe](registry.RenameOldKeys(got.Recipe)), decodeAs[gen.ModelTrust](registry.RenameOldKeys(got.Trust))
	if got.RuleExamples > 0 {
		m.RuleExamples = &got.RuleExamples
	}
	if len(got.Bands) > 0 {
		bands := make([]gen.RuleBand, 0, len(got.Bands))
		for _, b := range got.Bands {
			bands = append(bands, gen.RuleBand{Label: b.Label, Examples: b.Examples, Rate: b.Rate})
		}
		m.Bands = &bands
	}
}

func buildLoop(r home.Rollup, st brain.State, actions []home.Action) []loopStep {
	notice := loopStep{Step: "notice", Label: "Notice facts in the data", State: "waiting"}
	if t := parseBuiltAt(r.BuiltAt); t != nil {
		notice.State, notice.At = "done", t
	}
	predict := loopStep{Step: "predict", Label: "Predict outcomes with models", State: "waiting"}
	learn := loopStep{Step: "learn", Label: "Learn again from new data", State: "waiting", Note: optionalText("after each ingest and weekly")}
	if t := parseBuiltAt(st.LearnedAt); t != nil {
		predict.State, predict.At, learn.State, learn.At = "done", t, "done", t
	}
	if st.Status == brain.StateLearning {
		learn.State, learn.At = "running", &st.StartedAt
		learn.Note = optionalText(fmt.Sprintf("estimated cost %.2f USD", st.Estimate))
	}
	decide := loopStep{Step: "decide", Label: "Rank actions by expected value", State: "waiting"}
	if len(brain.Predictions(st)) > 0 {
		decide.State, decide.At = "done", predict.At
	}
	return []loopStep{
		notice, predict, decide,
		buildActStep(actions),
		learn,
	}
}

// markOutcomeModels lets a label or spec outcome's champion move the loop as the shop brain does: a champion
// predicts and ranks actions, and a champion that scored a newer version and checked its drift learned again.
func markOutcomeModels(loop []loopStep, models []gen.LearnedModel) {
	if len(loop) < 5 {
		return
	}
	for i := range models {
		m := &models[i]
		if m.State != "champion" || m.Card == nil {
			continue
		}
		markDone(&loop[1], m.Card.TrainedAt)
		markDone(&loop[2], m.Card.TrainedAt)
		if sc := m.Card.Scores; sc != nil && sc.ScoredAt != nil {
			markDone(&loop[4], sc.ScoredAt)
			if sc.DataVersion != nil {
				loop[4].Note = optionalText(fmt.Sprintf("scored version %d and checked its drift; after each ingest and weekly", *sc.DataVersion))
			}
		}
	}
}

func markDone(step *loopStep, at *time.Time) {
	if step.State == "running" {
		return
	}
	step.State = "done"
	if at != nil && (step.At == nil || at.After(*step.At)) {
		step.At = at
	}
}

func missingRoles(p brain.Plan) string {
	var parts []string
	for oi := range p.Outcomes {
		o := p.Outcomes[oi]
		reason := "needs " + o.Missing
		if o.Pack != nil {
			reason = o.Pack.Reason
		}
		parts = append(parts, o.Name+" "+reason)
	}
	if len(parts) == 0 {
		return "no label column, and no pack outcome fits this data"
	}
	return strings.Join(parts, "; ")
}

func familyRows(f home.Family) int64 {
	var n int64
	for _, m := range f.Members {
		n += m.Rows
	}
	return n
}

func (s *Server) readPredictions(ctx context.Context, id string) (map[string]home.Prediction, error) {
	if s.deps.Home.Blobs == nil {
		return nil, nil
	}
	st, _, err := brain.ReadState(ctx, s.deps.Home.Blobs, id)
	return brain.Predictions(st), err
}

// buildActStep says which actions are on, from the actions themselves, so every client sees the same loop.
func buildActStep(actions []home.Action) loopStep {
	act := loopStep{Step: "act", Label: "Run campaigns and data requests", State: "waiting"}
	var parts []string
	checks := 0
	for n := range actions {
		a := &actions[n]
		switch {
		case a.State == home.StateRunning || a.State == home.StateDone:
			parts = append(parts, onText(a))
			act.State = "done"
		case a.Kind == "check" && a.State == home.StateSuggested:
			checks++
		}
	}
	if checks == 1 {
		parts = append(parts, "1 check suggested")
	}
	if checks > 1 {
		parts = append(parts, fmt.Sprintf("%d checks suggested", checks))
	}
	if len(parts) > 0 {
		act.Note = optionalText(strings.Join(parts, "; "))
	}
	return act
}

func onText(a *home.Action) string {
	if a.Kind == home.KindStatus {
		return "Status columns on"
	}
	return a.Title + ": on"
}

// useOf is the one in-use state of a model and the actions that use it, by the same rule.
func useOf(m *brain.Model, actions []home.Action) (use *gen.ModelUse, ids *[]string) {
	u := brain.UseOf(m, actions)
	users := []string{}
	for i := range actions {
		if brain.UsesModel(&actions[i], m) {
			users = append(users, actions[i].ID)
		}
	}
	return &gen.ModelUse{State: u.State, Text: u.Text}, &users
}
