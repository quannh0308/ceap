package main

import (
	"context"
	"encoding/json"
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
	reserveTries   = 5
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
	// Kind is the budget kind the estimate is held under; a free ask runs under athena.
	Kind string `json:"kind,omitempty"`
	// ResultPK and ResultSK name the blob a run started without waiting writes its result to.
	ResultPK string `json:"resultPk,omitempty"`
	ResultSK string `json:"resultSk,omitempty"`
}

type result struct {
	Error        string        `json:"error,omitempty"`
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
	held, err := reserve(ctx, b, gate.Request{Unit: e.Unit, Step: step, USD: est.USD, TimeoutMinutes: timeoutMinutes, Record: e.Record, Kind: e.Kind})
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

// reserve holds the estimate, and tries again when another start changed the same budget items at the same time.
func reserve(ctx context.Context, b budget, r gate.Request) (gate.Response, error) {
	var err error
	for n := range reserveTries {
		var held gate.Response
		if held, err = b.Handle(ctx, r); !errors.Is(err, org.ErrConflict) {
			return held, err
		}
		time.Sleep(time.Duration(100*(n+1)) * time.Millisecond)
	}
	return gate.Response{}, err
}

type blobs interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
}

// keepResult writes a run's result, or its error, to the blob the event names, so a later read can finish the ask.
func keepResult(ctx context.Context, results blobs, e event, res result, runErr error) error {
	if e.ResultPK == "" {
		return runErr
	}
	if runErr != nil {
		res = result{Error: runErr.Error()}
	}
	body, err := json.Marshal(res)
	if err != nil {
		return fmt.Errorf("encode the result: %w", err)
	}
	if err := results.PutBlob(ctx, e.ResultPK, e.ResultSK, body, time.Now()); err != nil {
		return errors.Join(runErr, fmt.Errorf("keep the result: %w", err))
	}
	return nil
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
	results := store.NewBlobs(db, os.Getenv("CEAP_TABLE_NAME"))
	lambda.Start(func(ctx context.Context, e event) (result, error) {
		res, err := run(ctx, g, q, e)
		return res, keepResult(ctx, results, e, res, err)
	})
}
