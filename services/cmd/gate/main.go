package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/oklog/ulid/v2"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func readStageLimit(getenv func(string) string) float64 {
	v, err := strconv.ParseFloat(getenv("CEAP_DATA_JOBS_USD"), 64)
	if err != nil || v <= 0 {
		return 0
	}
	return v
}

func newGate(db *dynamodb.Client, table string, stageUSD float64) gate.Gate {
	orgs := store.NewOrgs(db, table)
	limits := &org.Limiter{Resolver: org.NewResolver(orgs, time.Now), Budgets: orgs, Now: time.Now, NewID: func() string { return ulid.Make().String() }, StageGlueUSD: stageUSD}
	return gate.Gate{Limits: limits, Costs: store.NewCosts(db, table), Now: time.Now}
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start gate: %v", err)
	}
	stageUSD := readStageLimit(os.Getenv)
	if stageUSD == 0 {
		log.Fatal("start gate: CEAP_DATA_JOBS_USD must be a positive number, so no heavy job starts with no limit")
	}
	g := newGate(dynamodb.NewFromConfig(awsCfg), os.Getenv("CEAP_TABLE_NAME"), stageUSD)
	lambda.Start(g.Handle)
}
