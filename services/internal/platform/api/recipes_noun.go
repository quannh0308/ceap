package api

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// unitNoun is what a recipe's picks are, for any family: a recipe that learns one of the family's outcomes picks the
// rows that outcome is about, by their table's own row noun; a recipe over the whole table reads its rows; any other
// recipe counts by its unit.
func (s *Server) unitNoun(ctx context.Context, f home.Family, r mr.Recipe) string {
	if table := s.outcomeRows(ctx, f, r); table != "" {
		return home.Plural(f.Noun(table))
	}
	if r.Unit.Kind == mr.UnitDataset {
		return home.Plural(f.Noun(cmpText(r.Table == "", f.ID, r.Table)))
	}
	return mr.UnitPlural(r.Unit.Kind)
}

// outcomeRows is the table whose rows the family outcome a recipe learns is about, or "" when it learns none: a
// label's own table, or the entity table its spec names.
func (s *Server) outcomeRows(ctx context.Context, f home.Family, r mr.Recipe) string {
	train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if train.Model == "" || strings.Contains(train.Model, "@") {
		return ""
	}
	for i := range f.Labels {
		if l := f.Labels[i]; "label-"+l.Dataset+"-"+l.Column == train.Model {
			return l.Dataset
		}
	}
	if s.deps.Home.Blobs == nil {
		return ""
	}
	st, found, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, cmpText(f.ID == "", r.Family, f.ID), train.Model)
	if err != nil || !found {
		return ""
	}
	var spec brain.Spec
	if json.Unmarshal(st.Spec, &spec) != nil {
		return ""
	}
	return cmpText(spec.Entity.Table == "", spec.Label.Table, spec.Entity.Table)
}
