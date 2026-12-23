package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// modelFacts are what a live recipe's state line may say about the model it scores with, when that model is the
// family's own outcome model and not one the recipe trained: whether such a model was learned for this data, the data
// it needs and the family lacks, and why CEAP refused its last run.
type modelFacts struct {
	outcome, missing, refused string
	learned                   bool
}

// modelFactsOf reads the facts for any recipe whose live pointer names no trained model of its own and whose train
// block names an outcome: the outcome's champion, its last refusal and the table its target needs.
func (s *Server) modelFactsOf(ctx context.Context, d RecipeDeps, r mr.Recipe, live *gen.RecipeLive) modelFacts {
	train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if _, _, finder := finderOf(r); live == nil || live.ModelVersion != 0 || train.Model == "" || finder {
		return modelFacts{}
	}
	m := modelFacts{outcome: train.Model, missing: missingData(ctx, d, r.RecipeID)}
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
	st, _, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, r.Family, train.Model)
	if err != nil {
		slog.WarnContext(ctx, "read the outcome of a recipe failed", "recipe", r.RecipeID, "error", err)
		return m
	}
	m.learned = len(st.Champion) > 0
	if st.Latest != nil && st.Latest.State == "refused" {
		m.refused = plain.Text(st.Latest.Reason)
	}
	return m
}

// noModelWhy says in words why no model is in use for a recipe whose facts say none was learned for this data.
func (m modelFacts) noModelWhy() string {
	switch {
	case m.missing != "":
		return strings.TrimSuffix(m.missing, ".")
	case m.refused != "":
		return "CEAP refused its last run: " + m.refused
	}
	return "no model has been learned for this data yet"
}

// stateHits is CEAP's own check of a state line against the facts the hidden reason and the Pipeline read: a line that
// names a model the family does not have.
func stateHits(state string, m modelFacts) []string {
	if m.outcome == "" || m.learned || !strings.Contains(state, "model CEAP learned") {
		return nil
	}
	return []string{fmt.Sprintf("The state line says it uses the model CEAP learned for this data, but %s.", reasonWords(m.noModelWhy()))}
}

// reasonWords lowers the first letter of a reason that follows a comma, and keeps a name such as CEAP as it is.
func reasonWords(s string) string {
	if strings.HasPrefix(s, "CEAP") {
		return s
	}
	return lowerFirst(s)
}
