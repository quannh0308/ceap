package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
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
	return gen.GetDataBrain200JSONResponse(out), err
}

func (s *Server) StartBrainLearning(ctx context.Context, req gen.StartBrainLearningRequestObject) (gen.StartBrainLearningResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil || s.deps.Home.Brain == nil || s.deps.Home.BrainJob == "" {
		return nil, ErrBrainJobMissing
	}
	p, err := s.planFor(ctx, f)
	if err != nil {
		return nil, err
	}
	if len(p.Supported()) == 0 {
		return nil, &dataset.FieldError{Field: "id", Reason: "the family has no outcome to learn: " + missingRoles(p)}
	}
	if _, err := brain.StartLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Brain, s.deps.Home.BrainJob, p, familyRows(f), s.deps.Now().UTC()); err != nil {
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

// LearnBrains relearns every family that learned before; the weekly schedule calls it.
func (s *Server) LearnBrains(ctx context.Context) error {
	if s.deps.Home.Blobs == nil || s.deps.Home.Brain == nil {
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
		p, err := s.planFor(ctx, f)
		if err != nil {
			return err
		}
		if err := s.addRemedy(ctx, &p); err != nil {
			return err
		}
		if _, err := brain.StartLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Brain, s.deps.Home.BrainJob, p, familyRows(f), s.deps.Now().UTC()); err != nil {
			return fmt.Errorf("weekly learn of %s: %w", id, err)
		}
	}
	return nil
}

func (s *Server) refreshBrain(ctx context.Context, f home.Family) error {
	if s.deps.Home.Blobs == nil || s.deps.Home.Brain == nil || s.deps.Home.BrainJob == "" {
		return nil
	}
	p, err := s.planFor(ctx, f)
	if err != nil {
		return err
	}
	if err := s.addRemedy(ctx, &p); err != nil {
		return err
	}
	_, err = brain.RefreshLearning(ctx, s.deps.Home.Blobs, s.deps.Home.Brain, s.deps.Home.BrainJob, p, familyRows(f), s.deps.Now().UTC())
	return err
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
	switch {
	case len(p.Supported()) == 0:
		out.Reason = optionalText("the family has no outcome to learn: " + missingRoles(p))
	case st.Status != "":
		out.State = st.Status
	default:
		out.State = brain.StateNotSetUp
		out.Reason = optionalText(fmt.Sprintf("not learned yet; one run costs about %.2f USD", brain.EstimateCost(familyRows(f))))
	}
	for _, o := range p.Outcomes {
		lm := countLabels(f, describeModel(o, st))
		for i := range st.Models {
			if st.Models[i].Name == o.Name && st.Models[i].Version > 0 {
				lm.Use, lm.ActionIds = useOf(&st.Models[i], actions)
			}
		}
		out.Models = append(out.Models, lm)
	}
	out.Loop = buildLoop(rollup, st, actions)
	markNoticed(out.Loop, minedAt)
	return out, nil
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
		m.State, m.Reason = "by_app", optionalText("learned by the "+packs.AppTitle(p.App)+" app: "+p.Reason)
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

func countLabels(f home.Family, m gen.LearnedModel) gen.LearnedModel {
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

func missingRoles(p brain.Plan) string {
	var parts []string
	for _, o := range p.Outcomes {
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
