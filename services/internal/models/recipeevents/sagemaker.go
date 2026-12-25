package recipeevents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/recipefeatures"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
)

// SageMakerServer scores one event with a version SageMaker trained; *recipefeatures.Server is one.
type SageMakerServer interface {
	Serve(ctx context.Context, v recipefeatures.Version, unitKey string, record map[string]any, now time.Time) (recipefeatures.Scored, error)
}

// modelReader reads a model item; the recipe store is one.
type modelReader interface {
	GetModel(ctx context.Context, recipeID string, n int) (mr.Model, error)
}

// sageMakerModel is the live model's item when SageMaker trained it. A version with no item, or a store that cannot
// read items, keeps today's path.
func (l *Lane) sageMakerModel(ctx context.Context, recipeID string, version int) (mr.Model, bool, error) {
	models, ok := l.Recipes.(modelReader)
	if !ok {
		return mr.Model{}, false, nil
	}
	m, err := models.GetModel(ctx, recipeID, version)
	if errors.Is(err, mr.ErrNotFound) {
		return mr.Model{}, false, nil
	}
	if err != nil {
		return mr.Model{}, false, fmt.Errorf("read model version %d of recipe %s to pick its scorer: %w", version, recipeID, err)
	}
	return m, m.Backend == mr.BackendSageMaker, nil
}

func (l *Lane) serveSageMaker(ctx context.Context, r mr.Recipe, m mr.Model, e Event, now time.Time) (liveScore, error) {
	server, err := l.sageMakerServer(ctx)
	if err != nil {
		return liveScore{}, err
	}
	v := recipefeatures.Version{RecipeID: r.RecipeID, Number: m.Version, Path: m.Path, Learner: m.Learner, Endpoint: m.EndpointName}
	got, err := server.Serve(ctx, v, e.UnitKey, e.Record, now)
	if errors.Is(err, recipefeatures.ErrMismatch) || errors.Is(err, recipefeatures.ErrNotServable) {
		return liveScore{refused: err.Error()}, nil
	}
	if err != nil {
		return liveScore{}, err
	}
	if !recipefeatures.Finite(got.Score) || !recipefeatures.Finite(got.Chance) {
		return liveScore{refused: fmt.Sprintf("model version %d gave no finite score for this event; nothing was scored", m.Version)}, nil
	}
	return liveScore{score: got.Score, chance: got.Chance, sageMaker: true, words: got.Words}, nil
}

func (l *Lane) sageMakerServer(ctx context.Context) (SageMakerServer, error) {
	l.smOnce.Do(func() {
		if l.SageMaker != nil {
			return
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			l.smErr = fmt.Errorf("load the AWS config of the SageMaker scorer: %w", err)
			return
		}
		l.SageMaker = &recipefeatures.Server{
			Objects:  l.Objects,
			Online:   recipefeatures.DynamoOnline{DB: dynamodb.NewFromConfig(cfg), Table: os.Getenv("CEAP_TABLE_NAME")},
			Embedder: recipefeatures.BedrockEmbedder{Client: bedrockruntime.NewFromConfig(cfg)},
			Endpoint: recipefeatures.SageMakerEndpoint{Client: smapi.Runtime(cfg)},
		}
	})
	return l.SageMaker, l.smErr
}
