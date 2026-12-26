package api

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// copyDenied refuses every write to a model's champion read copy, as a role without that grant does.
type copyDenied struct{ *recipetest.DB }

func (copyDenied) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	return nil, errors.New("AccessDeniedException: not authorized to perform: dynamodb:UpdateItem on " + aws.ToString(in.TableName))
}

func TestAnAcceptWhoseReadCopyFailsAnswersWithTheStoredMove(t *testing.T) {
	ctx := context.Background()
	db, objects := recipetest.NewDB(), &recipetest.S3{}
	plain := mr.NewStore(db, objects, "state", "artifacts")
	denied := mr.NewStore(copyDenied{db}, objects, "state", "artifacts")
	var hooked []string
	denied.PostMoveHooks = []mr.PostMoveHook{func(_ context.Context, id string, _ mr.MoveRecord) error {
		hooked = append(hooked, id)
		return nil
	}}
	h := newHomeFixture()
	h.deps.Recipes = RecipeDeps{Store: denied, Flows: &recordingFlows{}, Outputs: objectOutputs{s3: objects}}
	h.deps.NewID = func() string { return "01TEST" }
	g := recipeRig{s: NewServer(config.Config{}, h.deps), store: denied, s3: objects}
	g.create(t)
	if err := plain.PutModel(ctx, "shop-repeat", mr.Model{Version: 1, RecipeVersion: 1, Ref: "shop-repeat", Path: "models/shop-repeat/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	v1 := 1
	out, err := g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeAccept{RecipeVersion: &v1, ModelVersion: &v1}})
	if err != nil {
		t.Fatalf("the move is live, so the API must not answer an error: %v", err)
	}
	ok, _ := out.(gen.AcceptRecipe200JSONResponse)
	if ok.Move == nil || ok.Move.To.ModelVersion != 1 || len(hooked) != 1 || hooked[0] != "shop-repeat" {
		t.Fatalf("answer %+v hooked %v", out, hooked)
	}
	live, err := plain.GetLive(ctx, "shop-repeat")
	if err != nil || live.Champion.Version != 1 {
		t.Fatalf("LIVE %+v %v", live, err)
	}
	if it := db.Items["MODEL#shop-repeat|CHAMPION"]; it != nil {
		t.Fatalf("the denied copy was written: %v", it)
	}
}
