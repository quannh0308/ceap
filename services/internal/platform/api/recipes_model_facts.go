package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// modelFacts are what a live recipe's state line may say about the model it scores with, when that model is the
// family's own outcome model and not one the recipe trained: whether such a model was learned for this data, the data
// it needs and the family lacks, and why CEAP refused its last run.
type modelFacts struct {
	outcome, missing, refused string
	learned                   bool
	// failed is why the outcome's model did not pass its checks, from the same card the Models page reads, or "".
	failed string
	// unlearnable is why the train gates refuse the recipe's label column today, or "".
	unlearnable string
}

// modelFactsOf reads the facts for any recipe whose live pointer names no trained model of its own and whose train
// block names an outcome: the outcome's champion, its last refusal and the table its target needs.
func (s *Server) modelFactsOf(ctx context.Context, d RecipeDeps, f home.Family, r mr.Recipe, live *gen.RecipeLive) modelFacts {
	train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if _, _, finder := finderOf(r); live == nil || live.ModelVersion != 0 || train.Model == "" || finder {
		return modelFacts{}
	}
	m := modelFacts{outcome: train.Model, missing: missingData(ctx, d, r.RecipeID), unlearnable: labelRefusal(f, train.Model)}
	if strings.Contains(train.Model, "@") {
		if s.deps.Models.Registry == nil {
			return modelFacts{}
		}
		_, found, err := s.deps.Models.Registry.GetChampion(ctx, train.Model)
		if err != nil {
			slog.WarnContext(ctx, "read the champion of a recipe's model failed", "recipe", r.RecipeID, "error", err)
			return modelFacts{}
		}
		m.learned = found
		return m
	}
	if s.deps.Home.Blobs == nil {
		return m
	}
	st, found, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, r.Family, train.Model)
	if err != nil {
		slog.WarnContext(ctx, "read the outcome of a recipe failed", "recipe", r.RecipeID, "error", err)
		return m
	}
	m.learned = len(st.Champion) > 0
	if st.Latest != nil && st.Latest.State == "refused" {
		m.refused = plain.Text(st.Latest.Reason)
	}
	if c := s.modelsCard(ctx, f, train.Model, st, found); !m.learned && c != nil && c.State == "failed" {
		m.failed = cmp.Or(plain.Text(c.Reason), "its first run did not pass its checks")
	}
	return m
}

// modelsCard is the card of an outcome the Models page shows: the accepted run's, else the capped first model's on
// the version of the table the outcome reads.
func (s *Server) modelsCard(ctx context.Context, f home.Family, name string, st brain.OutcomeState, accepted bool) *brain.OutcomeCard {
	if accepted && st.Latest != nil {
		return st.Latest
	}
	table := outcomeTable(f, name, st)
	if table == "" {
		return st.Latest
	}
	c, err := brain.ReadCard(ctx, s.deps.Home.Blobs, f.ID, brain.FirstKey(name, f.Table(table).Version))
	if err != nil || c == nil {
		return st.Latest
	}
	return c
}

// outcomeTable is the table an outcome learns from: a label's own table, else the label table its spec names.
func outcomeTable(f home.Family, name string, st brain.OutcomeState) string {
	for i := range f.Labels {
		if l := f.Labels[i]; "label-"+l.Dataset+"-"+l.Column == name {
			return l.Dataset
		}
	}
	var spec brain.Spec
	if json.Unmarshal(st.Spec, &spec) == nil {
		return spec.Label.Table
	}
	return ""
}

// labelRefusal is why the train gates refuse the label column a model learns, for a model named after a label, or "".
func labelRefusal(f home.Family, model string) string {
	for i := range f.Labels {
		if l := f.Labels[i]; "label-"+l.Dataset+"-"+l.Column == model {
			return l.Unlearnable()
		}
	}
	return ""
}

// noModelWhy says in words why no model is in use for a recipe whose facts say none was learned for this data.
func (m modelFacts) noModelWhy() string {
	switch {
	case m.unlearnable != "":
		return "its train step refuses this label, " + m.unlearnable
	case m.missing != "":
		return strings.TrimSuffix(m.missing, ".")
	case m.refused != "":
		return "CEAP refused its last run: " + m.refused
	}
	return "no model has been learned for this data yet"
}

// stateHits is CEAP's own check of a state line against the facts the hidden reason, the Pipeline and the Models page
// read: a line that names a model the family does not have, or that says nothing of a model run Models shows failed.
func stateHits(state string, m modelFacts) []string {
	var hits []string
	if m.outcome != "" && !m.learned && strings.Contains(state, "model CEAP learned") {
		hits = append(hits, fmt.Sprintf("The state line says it uses the model CEAP learned for this data, but %s.", reasonWords(m.noModelWhy())))
	}
	if m.unlearnable != "" {
		hits = append(hits, fmt.Sprintf("This recipe is live, but the train gates refuse its label (%s), so every run of it fails; the recipe filer no longer proposes such a recipe.", m.unlearnable))
	}
	if m.failed != "" && !strings.Contains(state, "did not pass") {
		hits = append(hits, fmt.Sprintf("The Models page says this recipe's model did not pass its checks (%s), but its state line reads %q.", strings.TrimSuffix(m.failed, "."), state))
	}
	return hits
}

// reasonWords lowers the first letter of a reason that follows a comma, and keeps a name such as CEAP as it is.
func reasonWords(s string) string {
	if strings.HasPrefix(s, "CEAP") {
		return s
	}
	return lowerFirst(s)
}
