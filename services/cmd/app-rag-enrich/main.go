package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3vectors"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func main() {
	obs.Install(os.Stdout)
	awsCfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Fatalf("start rag-enrich: %v", err)
	}
	stage := os.Getenv("CEAP_STAGE")
	db := dynamodb.NewFromConfig(awsCfg)
	table := appkit.KeysTableName(stage, ragenrich.AppID)
	br := llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), nil, nil), "rag-enrich", slog.Default())
	topK, _ := strconv.Atoi(os.Getenv("CEAP_CONFIG_TOP_K"))
	deps := ragenrich.Deps{
		Embedder: ragenrich.BedrockEmbedder{Client: br, Model: os.Getenv("CEAP_CONFIG_EMBEDDING_MODEL")},
		Model:    br, Vectors: ragenrich.S3Vectors{Client: s3vectors.NewFromConfig(awsCfg), Bucket: os.Getenv("CEAP_VECTOR_BUCKET")},
		Sources: ragenrich.DynamoSources{Client: db, Table: table}, Stage: stage,
		EmbedModel: os.Getenv("CEAP_CONFIG_EMBEDDING_MODEL"), TextModel: os.Getenv("CEAP_CONFIG_TEXT_MODEL"), TopK: topK, Now: time.Now,
	}
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	h := appkit.Handler{Secrets: secrets, Stage: stage, AppID: ragenrich.AppID, Keys: appkit.DynamoKeys{Client: db, Table: table}, Now: time.Now,
		Act: func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error) {
			return ragenrich.Act(ctx, deps, req)
		}}
	lambda.Start(h.HandleEvent)
}
