package main

import (
	"context"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/smithy-go/middleware"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

const RoleArm = "arm"

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithAPIOptions([]func(*middleware.Stack) error{touch.Middleware}))
	if err != nil {
		log.Fatalf("start blockrun: %v", err)
	}
	objects := s3.NewFromConfig(cfg)
	stage, bucket := os.Getenv("CEAP_STAGE"), os.Getenv("CEAP_ARTIFACTS_BUCKET")
	st := mr.NewStore(dynamodb.NewFromConfig(cfg), objects, os.Getenv("CEAP_TABLE_NAME"), bucket)
	st.PostMoveHooks = append(st.PostMoveHooks, mr.SyncAfterMove(lambdasvc.NewFromConfig(cfg), os.Getenv("CEAP_REGISTRY_SYNC_FUNCTION")),
		mr.EndpointsAfterMove(lambdasvc.NewFromConfig(cfg), os.Getenv("CEAP_ENDPOINTS_FUNCTION")))
	deps := runner.Deps{Store: st, Objects: objects,
		Bucket: bucket, Metrics: cloudwatch.NewFromConfig(cfg), Stage: stage, Handlers: Handlers(), Tasks: Tasks(), Swap: swapServing}
	if prefix := os.Getenv("CEAP_RECIPE_EXECUTION_PREFIX"); prefix != "" {
		flows := recipeExecutions{api: sfn.NewFromConfig(cfg), prefix: prefix}
		deps.Running, flowRunning = flows, flows
	}
	if os.Getenv("CEAP_BLOCKRUN_ROLE") == RoleArm {
		deps.Secrets = mr.NewArmSecrets(secretsmanager.NewFromConfig(cfg), stage)
	}
	r := runner.New(deps)
	lambda.Start(func(ctx context.Context, req runner.Request) (runner.Response, error) {
		resp, err := r.Handle(ctx, req)
		return resp, runner.AsLambdaError(err)
	})
}
