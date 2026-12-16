package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/oklog/ulid/v2"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	queryWait      = 13 * time.Minute
	timeoutMinutes = 15
)

var errNoSQL = errors.New("a heavy query needs its SQL and the bytes it reads")

// event is one heavy query: its unit, its SQL, and the bytes the estimate says it reads.
type event struct {
	Unit   string       `json:"unit"`
	SQL    string       `json:"sql"`
	Params []string     `json:"params"`
	Bytes  int64        `json:"bytes"`
	Step   string       `json:"step"`
	Record *gate.Record `json:"record"`
}

type result struct {
	Rows         []readout.Row `json:"rows"`
	QueryID      string        `json:"queryId"`
	ScannedBytes int64         `json:"scannedBytes"`
	EstimateUSD  float64       `json:"estimateUsd"`
	ActualUSD    float64       `json:"actualUsd"`
}

type budget interface {
	Handle(ctx context.Context, r gate.Request) (gate.Response, error)
}

type runner interface {
	RunMeasured(ctx context.Context, sql string, params []string) ([]readout.Row, string, int64, error)
}

// run holds the query's estimate on its unit before it starts, runs it in the heavy workgroup and settles what it scanned.
func run(ctx context.Context, b budget, q runner, e event) (result, error) {
	if e.SQL == "" || e.Bytes <= 0 {
		return result{}, errNoSQL
	}
	step := e.Step
	if step == "" {
		step = "query"
	}
	est := estimate.Athena(e.Bytes)
	held, err := b.Handle(ctx, gate.Request{Unit: e.Unit, Step: step, USD: est.USD, TimeoutMinutes: timeoutMinutes, Record: e.Record})
	if err != nil {
		return result{}, err
	}
	rows, id, scanned, err := q.RunMeasured(ctx, e.SQL, e.Params)
	actual := 0.0
	if scanned > 0 {
		actual = estimate.Athena(scanned).USD
	}
	_, settleErr := b.Handle(ctx, gate.Request{Op: gate.OpSettle, Reservation: held.Reservation, Cost: actual, Step: step, Record: e.Record})
	if err != nil {
		return result{}, errors.Join(fmt.Errorf("heavy query %s: %w", id, err), settleErr)
	}
	if len(rows) > readout.MaxRows {
		rows = rows[:readout.MaxRows]
	}
	return result{Rows: rows, QueryID: id, ScannedBytes: scanned, EstimateUSD: est.USD, ActualUSD: actual}, settleErr
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start heavy query: %v", err)
	}
	db := dynamodb.NewFromConfig(awsCfg)
	orgs := store.NewOrgs(db, os.Getenv("CEAP_TABLE_NAME"))
	limits := &org.Limiter{Resolver: org.NewResolver(orgs, time.Now), Budgets: orgs, Now: time.Now, NewID: func() string { return ulid.Make().String() },
		StageGlueUSD: org.ReadStageGlueUSD(os.Getenv)}
	if limits.StageGlueUSD == 0 {
		log.Fatal("start heavy query: CEAP_DATA_JOBS_USD must be a positive number")
	}
	g := gate.Gate{Limits: limits, Costs: store.NewCosts(db, os.Getenv("CEAP_TABLE_NAME")), Now: time.Now}
	q := readout.NewAthenaRunner(athena.NewFromConfig(awsCfg), os.Getenv("CEAP_HEAVY_WORKGROUP"), os.Getenv("CEAP_TABLE_CATALOG"), dataset.SleepContext).WithWait(queryWait)
	lambda.Start(func(ctx context.Context, e event) (result, error) { return run(ctx, g, q, e) })
}
