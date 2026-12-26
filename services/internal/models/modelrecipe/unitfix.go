package modelrecipe

import (
	"context"
	"fmt"
	"slices"
)

// MadeHowUnit marks a recipe version CEAP wrote only to correct a unit kind its key no longer names.
const MadeHowUnit = "unit"

// ceapWays are the ways CEAP writes a recipe version by itself; a version made any other way is a person's own.
var ceapWays = []string{MadeHowFiler, "migration", "remedy", MadeHowUnit}

// UnitFix is what CorrectUnit did to one recipe.
type UnitFix struct {
	RecipeID string
	From, To int
	Kind     string
	Moved    bool
	Kept     string
}

// CorrectUnit writes a new version of a recipe whose newest version keeps a unit kind its key no longer names, with
// the kind the key names, and moves a live pointer that held that version onto it with the same model. A version a
// person made is never touched: its unit is the person's own choice, and the recipe page's check keeps saying so.
func (s *Store) CorrectUnit(ctx context.Context, recipeID string, units map[string][]string) (UnitFix, error) {
	fix := UnitFix{RecipeID: recipeID}
	next, err := s.NextVersion(ctx, recipeID)
	if err != nil || next < 2 {
		return fix, err
	}
	fix.From = next - 1
	v, err := s.GetVersion(ctx, recipeID, fix.From)
	if err != nil {
		return fix, err
	}
	r, err := v.Recipe()
	if err != nil {
		return fix, err
	}
	kind, wrong := UnitCorrection(r, units)
	switch {
	case !wrong:
		return fix, nil
	case !slices.Contains(ceapWays, v.MadeHow):
		fix.Kept = fmt.Sprintf("version %d was made by a person (%s), so its unit stays %s", fix.From, v.MadeHow, r.Unit.Kind)
		return fix, nil
	}
	old := r.Unit.Kind
	r.Unit.Kind, fix.Kind, fix.To = kind, kind, next
	if err := s.PutVersion(ctx, r, Version{Version: next, MadeBy: MadeByCEAP, MadeHow: MadeHowUnit, From: fix.From}); err != nil {
		return fix, err
	}
	live, hasLive, err := s.readLive(ctx, recipeID)
	if err != nil || !hasLive || live.RecipeVersion != fix.From {
		return fix, err
	}
	_, err = s.Move(ctx, MoveRequest{RecipeID: recipeID, Kind: MoveAccept, To: Pointer{RecipeVersion: next, ModelVersion: live.Champion.Version}, By: MadeByCEAP,
		Reason: fmt.Sprintf("CEAP corrected the unit from %s to %s, which its key names; the model is unchanged", old, kind)})
	fix.Moved = err == nil
	return fix, err
}
