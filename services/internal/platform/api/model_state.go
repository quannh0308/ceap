package api

import (
	"context"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// Model states every page reads the same way: What CEAP learned is the one source.
const (
	ModelChampion = "champion"
	ModelRejected = "rejected"
	ModelTraining = "training"
)

// learnedModels are the family's models as What CEAP learned shows them: the ones a run judged or is training,
// with the state that page gives. The picture, the tab badges and Pipeline read this list, so they never disagree.
func (s *Server) learnedModels(ctx context.Context, f home.Family) ([]brain.Model, error) {
	b, err := s.readBrain(ctx, f, nil, time.Time{})
	if err != nil {
		return nil, err
	}
	var out []brain.Model
	for i := range b.Models {
		if m, ok := judgedModel(&b.Models[i]); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// judgedModel reads a learned model that a run judged or is training; a suggestion or a model with no labels is not one.
func judgedModel(lm *gen.LearnedModel) (brain.Model, bool) {
	switch lm.State {
	case ModelChampion, ModelRejected, ModelTraining:
	default:
		return brain.Model{}, false
	}
	m := brain.Model{Name: lm.Name, State: lm.State, AUC: lm.Auc, RuleAUC: lm.RuleAuc, Examples: lm.Examples, Positives: lm.Positives}
	if lm.TrainedAt != nil {
		m.TrainedAt = lm.TrainedAt.UTC().Format(time.RFC3339)
	}
	if c := lm.Card; c != nil {
		if m.AUC == nil {
			m.AUC = c.Auc
		}
		if m.RuleAUC == nil {
			m.RuleAUC = c.RuleAuc
		}
		if m.TrainedAt == "" && c.TrainedAt != nil {
			m.TrainedAt = c.TrainedAt.UTC().Format(time.RFC3339)
		}
	}
	if lm.Decider != nil {
		m.Decider = *lm.Decider
	}
	return m, true
}

// latestTrained is the newest train time of the models, as RFC 3339, or "".
func latestTrained(models []brain.Model) string {
	var last time.Time
	for i := range models {
		if t, err := time.Parse(time.RFC3339, models[i].TrainedAt); err == nil && t.After(last) {
			last = t
		}
	}
	if last.IsZero() {
		return ""
	}
	return last.UTC().Format(time.RFC3339)
}

// mergeModels adds to the brain state the models What CEAP learned judged, so Pipeline counts the same models and
// sees a family with a judged model as learned.
func mergeModels(st brain.State, learned bool, models []brain.Model) (brain.State, bool) {
	for i := range models {
		if !slices.ContainsFunc(st.Models, func(m brain.Model) bool { return m.Name == models[i].Name }) {
			st.Models = append(st.Models, models[i])
		}
	}
	if len(models) > 0 {
		learned = true
		if st.LearnedAt == "" {
			st.LearnedAt = latestTrained(models)
		}
	}
	return st, learned
}
