package modelrecipe_test

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func rowRecipe(id string) mr.Recipe {
	return mr.Recipe{Schema: mr.Schema, RecipeID: id, Family: "cards", Table: "card_history", Purpose: mr.PurposeClassify,
		Unit: mr.Unit{Kind: mr.UnitCustomer, Key: []string{"row_id"}}}
}

func TestACEAPMadeRecipeWhoseKeyNamesNoCustomerTakesItsRowsAndItsLivePointerFollows(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	if err := s.PutVersion(ctx, rowRecipe("migrated"), mr.Version{Version: 1, MadeBy: "migration", MadeHow: "migration"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, mr.MoveRequest{RecipeID: "migrated", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1}, By: "migration"}); err != nil {
		t.Fatal(err)
	}
	fix, err := s.CorrectUnit(ctx, "migrated", nil)
	if err != nil || fix.To != 2 || fix.Kind != mr.UnitRow || !fix.Moved {
		t.Fatalf("%+v %v", fix, err)
	}
	v, _ := s.GetVersion(ctx, "migrated", 2)
	r, _ := v.Recipe()
	if r.Unit.Kind != mr.UnitRow || v.MadeHow != mr.MadeHowUnit || v.From != 1 || mr.UnitMismatch(r, nil) != "" {
		t.Fatalf("version 2: %+v %+v", v, r.Unit)
	}
	if live, err := s.GetLive(ctx, "migrated"); err != nil || live.RecipeVersion != 2 {
		t.Fatalf("the live pointer must follow the corrected version: %+v %v", live, err)
	}
	if again, err := s.CorrectUnit(ctx, "migrated", nil); err != nil || again.To != 0 {
		t.Fatalf("a corrected recipe is left alone: %+v %v", again, err)
	}
}

func TestAPersonsRecipeAndAKeyTheFamilyGivesToTheUnitKeepTheirKind(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	if err := s.PutVersion(ctx, rowRecipe("own"), mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	kept, err := s.CorrectUnit(ctx, "own", nil)
	if err != nil || kept.To != 0 || !strings.Contains(kept.Kept, "made by a person") {
		t.Fatalf("a person's own version must be kept: %+v %v", kept, err)
	}
	if n, _ := s.NextVersion(ctx, "own"); n != 2 {
		t.Fatalf("a person's recipe got a new version: next %d", n)
	}
	units := map[string][]string{mr.UnitCustomer: {"row_id"}}
	if err := s.PutVersion(ctx, rowRecipe("named"), mr.Version{Version: 1, MadeBy: mr.MadeByCEAP, MadeHow: mr.MadeHowFiler}); err != nil {
		t.Fatal(err)
	}
	if fix, err := s.CorrectUnit(ctx, "named", units); err != nil || fix.To != 0 {
		t.Fatalf("a key the family reading gives to customers stays customers: %+v %v", fix, err)
	}
}
