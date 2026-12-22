package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// GetRecipeLists reads a recipe's dated target lists as counts, with their send state and measure; it never reads
// the unit keys.
func (s *Server) GetRecipeLists(ctx context.Context, req gen.GetRecipeListsRequestObject) (gen.GetRecipeListsResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if d.Lists == nil {
		return gen.GetRecipeLists501JSONResponse{NotImplementedJSONResponse: notBuilt("the target lists")}, nil
	}
	versions, err := d.Store.Versions(ctx, req.Rid)
	if err != nil || len(versions) == 0 {
		return nil, errors.Join(err, fmt.Errorf("recipe %s: %w", req.Rid, mr.ErrNotFound))
	}
	r, err := versions[0].Recipe()
	if err != nil || !inFamily(s.recipeFamily(ctx, req.Id), r.Family) {
		return nil, errors.Join(err, fmt.Errorf("recipe %s of %s: %w", req.Rid, req.Id, mr.ErrNotFound))
	}
	lists, err := d.Lists.Lists(ctx, req.Rid)
	if err != nil {
		return nil, err
	}
	out := gen.RecipeLists{Lists: []gen.RecipeListRow{}}
	for j := range lists {
		l := lists[j]
		day, err := time.Parse(time.DateOnly, l.ListDate)
		if err != nil {
			continue
		}
		treated, holdout, sent, _ := l.Counts()
		noun := mr.UnitPlural(r.Unit.Kind)
		row := gen.RecipeListRow{ListDate: openapi_types.Date{Time: day}, RunId: l.RunID, Treated: treated, Holdout: holdout, Sent: &sent, Practice: &l.Practice, UnitNoun: &noun}
		if words := listMeasure(l.Measure, l.SendState); words != "" {
			row.Measure = &words
		}
		out.Lists = append(out.Lists, row)
	}
	return gen.GetRecipeLists200JSONResponse(out), nil
}

func listMeasure(measure, state string) string {
	if measure != "" {
		return measure
	}
	switch state {
	case "waiting":
		return "waiting for your approval"
	case "practice":
		return "practice: nothing was sent"
	}
	return ""
}

// maxMembers is the most units the one-list route words.
const maxMembers = 500

// GetRecipeList reads one dated target list with its units in words. A list whose unit names people returns its counts
// only and says why, as the lists route does.
func (s *Server) GetRecipeList(ctx context.Context, req gen.GetRecipeListRequestObject) (gen.GetRecipeListResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if d.Lists == nil || d.Outputs == nil {
		return gen.GetRecipeList501JSONResponse{NotImplementedJSONResponse: notBuilt("one target list")}, nil
	}
	versions, err := d.Store.Versions(ctx, req.Rid)
	if err != nil || len(versions) == 0 {
		return nil, errors.Join(err, fmt.Errorf("recipe %s: %w", req.Rid, mr.ErrNotFound))
	}
	r, err := versions[0].Recipe()
	if err != nil || !inFamily(s.recipeFamily(ctx, req.Id), r.Family) {
		return nil, errors.Join(err, fmt.Errorf("recipe %s of %s: %w", req.Rid, req.Id, mr.ErrNotFound))
	}
	lists, err := d.Lists.Lists(ctx, req.Rid)
	if err != nil {
		return nil, err
	}
	date := req.Date.Format(time.DateOnly)
	for j := range lists {
		if lists[j].ListDate == date {
			return gen.GetRecipeList200JSONResponse(s.listMembers(ctx, d, r, &lists[j])), nil
		}
	}
	return nil, fmt.Errorf("list %s of %s: %w", date, req.Rid, mr.ErrNotFound)
}

func (s *Server) listMembers(ctx context.Context, d RecipeDeps, r mr.Recipe, l *recipelists.List) gen.RecipeListRow {
	treated, holdout, sent, _ := l.Counts()
	day, _ := time.Parse(time.DateOnly, l.ListDate)
	noun := mr.UnitPlural(r.Unit.Kind)
	row := gen.RecipeListRow{ListDate: openapi_types.Date{Time: day}, RunId: l.RunID, Treated: treated, Holdout: holdout, Sent: &sent, Practice: &l.Practice, UnitNoun: &noun}
	if r.IsPersonUnit() || r.Unit.Kind == mr.UnitOrder {
		why := "This list names people, so CEAP shows its counts only."
		row.MembersHidden = &why
		return row
	}
	raw, err := d.Outputs.ReadOutput(ctx, l.ListKey)
	var snap struct {
		Units []struct {
			Key   string  `json:"unitKey"`
			Score float64 `json:"score"`
			Zone  string  `json:"zone"`
			At    string  `json:"at"`
			Arm   string  `json:"arm"`
		} `json:"units"`
	}
	if err != nil || json.Unmarshal(raw, &snap) != nil {
		why := "CEAP could not read this list's units."
		row.MembersHidden = &why
		return row
	}
	members := []gen.RecipeListMember{}
	for i := range snap.Units[:min(len(snap.Units), maxMembers)] {
		u := &snap.Units[i]
		arm := gen.RecipeListMemberArmTreated
		if u.Arm != mr.ArmTreated {
			arm = gen.RecipeListMemberArmHoldout
		}
		score := float32(u.Score)
		members = append(members, gen.RecipeListMember{Unit: memberWords(u.Key, u.Zone, u.At), Arm: arm, Score: &score})
	}
	row.Members = &members
	return row
}

// memberWords names one unit of a list: a zone-hour by its zone and time, any other unit by its key.
func memberWords(key, zone, at string) string {
	if zone == "" || at == "" {
		return plain.Text(key)
	}
	return zone + ", " + plain.Text(at)
}
