// Command registrysync mirrors CEAP's model versions into SageMaker model packages: after each move for one recipe,
// and once a day for every recipe with a package group, when it also sets back approvals changed elsewhere.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type syncer interface {
	Sync(ctx context.Context, recipeID string) (mr.SyncReport, error)
	SyncAll(ctx context.Context) ([]mr.SyncReport, error)
}

// handle runs one request: a recipe after its move, or the daily check of every recipe.
func handle(ctx context.Context, g syncer, req mr.SyncRequest) ([]mr.SyncReport, error) {
	switch {
	case req.RecipeID != "":
		rep, err := g.Sync(ctx, req.RecipeID)
		slog.InfoContext(ctx, "registry synced after a move", "recipe", req.RecipeID, "move", req.Move, "report", rep)
		return []mr.SyncReport{rep}, err
	case req.Check == "daily":
		reps, err := g.SyncAll(ctx)
		for i := range reps {
			if len(reps[i].Reverted) > 0 {
				slog.WarnContext(ctx, "registry set back an approval changed outside CEAP", "recipe", reps[i].RecipeID, "versions", reps[i].Reverted)
			}
		}
		return reps, err
	}
	return nil, errors.New("the registry sync needs a recipe id or the daily check")
}

func main() {
	cfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		slog.Error("load AWS config", "error", err)
		os.Exit(1)
	}
	store := mr.NewStore(dynamodb.NewFromConfig(cfg), nil, os.Getenv("CEAP_TABLE_NAME"), "")
	sm := newSageMaker(cfg)
	g := &mr.Registry{Store: store, Packages: sm, Jobs: sm, Stage: os.Getenv("CEAP_STAGE"), Now: time.Now}
	lambda.Start(func(ctx context.Context, req mr.SyncRequest) ([]mr.SyncReport, error) { return handle(ctx, g, req) })
}
