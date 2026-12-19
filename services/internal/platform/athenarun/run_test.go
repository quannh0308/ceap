package athenarun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
)

type fake struct {
	states []types.QueryExecutionState
	polls  int
	start  *athena.StartQueryExecutionInput
}

func (f *fake) StartQueryExecution(_ context.Context, in *athena.StartQueryExecutionInput, _ ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error) {
	f.start = in
	return &athena.StartQueryExecutionOutput{QueryExecutionId: aws.String("q1")}, nil
}

func (f *fake) GetQueryExecution(context.Context, *athena.GetQueryExecutionInput, ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	state := f.states[min(f.polls, len(f.states)-1)]
	f.polls++
	return &athena.GetQueryExecutionOutput{QueryExecution: &types.QueryExecution{Status: &types.QueryExecutionStatus{State: state},
		Statistics: &types.QueryExecutionStatistics{DataScannedInBytes: aws.Int64(42)}}}, nil
}

func (f *fake) GetQueryResults(_ context.Context, in *athena.GetQueryResultsInput, _ ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error) {
	row := func(v string) types.Row { return types.Row{Data: []types.Datum{{VarCharValue: aws.String(v)}}} }
	if in.NextToken == nil {
		return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{Rows: []types.Row{row("h"), row("a")}}, NextToken: aws.String("n")}, nil
	}
	return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{Rows: []types.Row{row("b")}}}, nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func TestRunWaitsReadsEveryPageAndSaysTheBytesScanned(t *testing.T) {
	f := &fake{states: []types.QueryExecutionState{types.QueryExecutionStateRunning, types.QueryExecutionStateSucceeded}}
	res, err := Runner{Client: f, Sleep: noSleep, Poll: time.Second, Polls: 5}.Run(context.Background(), Query{SQL: "SELECT 1", Workgroup: "w", Catalog: "c", Database: "ceap"})
	if err != nil || res.ID != "q1" || res.Scanned != 42 || len(res.Rows) != 3 || aws.ToString(f.start.QueryExecutionContext.Database) != "ceap" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := Strings(res.Rows); len(got) != 2 || got[1][0] != "b" {
		t.Fatalf("strings %v", got)
	}
	if Strings(nil) == nil {
		t.Fatal("no rows is an empty list")
	}
}

func TestRunSaysFailedAndPending(t *testing.T) {
	f := &fake{states: []types.QueryExecutionState{types.QueryExecutionStateFailed}}
	if _, err := (Runner{Client: f, Sleep: noSleep, Poll: time.Second, Polls: 5}).Run(context.Background(), Query{SQL: "x"}); !errors.Is(err, ErrFailed) || f.start.QueryExecutionContext != nil {
		t.Fatalf("failed: %v", err)
	}
	f = &fake{states: []types.QueryExecutionState{types.QueryExecutionStateRunning}}
	if _, err := (Runner{Client: f, Sleep: noSleep, Poll: time.Second, Polls: 3}).Run(context.Background(), Query{SQL: "x"}); !errors.Is(err, ErrPending) || f.polls != 3 {
		t.Fatalf("pending: %v after %d polls", err, f.polls)
	}
}

func TestCheckRowLimit(t *testing.T) {
	for sql, ok := range map[string]bool{
		"SELECT * FROM t":                           false,
		"SELECT * FROM t LIMIT 101":                 false,
		"SELECT * FROM (SELECT * FROM t LIMIT 5) x": false,
		"select a from t limit 100":                 true,
		"SELECT a FROM t LIMIT 5 OFFSET 10;":        true,
	} {
		if err := CheckRowLimit(sql, 0); (err == nil) != ok {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	if err := CheckRowLimit("SELECT a FROM t LIMIT 20", 10); !errors.Is(err, ErrNoLimit) {
		t.Fatalf("over the caller's own max: %v", err)
	}
}

// Every Athena statement of the services goes through Run, so a row cap and a gate can never be skipped.
func TestNoOtherFileStartsAnAthenaQuery(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, filepath.Join("athenarun", "run.go")) {
			return err
		}
		body, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(body), ".StartQueryExecution(") {
			found = append(found, path)
		}
		return err
	})
	if err != nil || len(found) != 0 {
		t.Fatalf("StartQueryExecution outside the runner: %v %v", found, err)
	}
}

func TestStartReturnsAtOnceAndReadFinishesTheQueryLater(t *testing.T) {
	f := &fake{states: []types.QueryExecutionState{types.QueryExecutionStateRunning, types.QueryExecutionStateSucceeded, types.QueryExecutionStateFailed}}
	r := Runner{Client: f, Sleep: noSleep}
	id, err := r.Start(context.Background(), Query{SQL: "SELECT 1", Workgroup: "w"})
	if err != nil || id != "q1" || f.polls != 0 {
		t.Fatalf("%s %v %d", id, err, f.polls)
	}
	if _, done, err := r.Read(context.Background(), id); done || err != nil {
		t.Fatalf("a running query read as done: %v", err)
	}
	res, done, err := r.Read(context.Background(), id)
	if !done || err != nil || res.Scanned != 42 || len(res.Rows) != 3 {
		t.Fatalf("%+v %v %v", res, done, err)
	}
	if _, done, err := r.Read(context.Background(), id); !done || !errors.Is(err, ErrFailed) {
		t.Fatalf("a failed query: %v %v", done, err)
	}
}

type scanLog struct{ billed []int64 }

func (s *scanLog) RecordScan(_ context.Context, billed int64) { s.billed = append(s.billed, billed) }

func TestEveryBilledQueryReachesTheLedgerAtLeastTenMB(t *testing.T) {
	log := &scanLog{}
	SetScanRecorder(log)
	defer SetScanRecorder(nil)
	r := Runner{Sleep: noSleep, Poll: time.Second, Polls: 5}
	for _, end := range []types.QueryExecutionState{types.QueryExecutionStateSucceeded, types.QueryExecutionStateCancelled, types.QueryExecutionStateFailed} {
		r.Client = &fake{states: []types.QueryExecutionState{types.QueryExecutionStateRunning, end}}
		_, _ = r.Run(context.Background(), Query{SQL: "SELECT 1"})
	}
	r.Client = &fake{states: []types.QueryExecutionState{types.QueryExecutionStateRunning, types.QueryExecutionStateSucceeded}}
	if _, done, _ := r.Read(context.Background(), "q1"); done {
		t.Fatal("a running query is not done")
	}
	if _, done, err := r.Read(context.Background(), "q1"); !done || err != nil {
		t.Fatalf("read %v %v", done, err)
	}
	if len(log.billed) != 3 || log.billed[0] != 10<<20 || log.billed[1] != 10<<20 || log.billed[2] != 10<<20 {
		t.Fatalf("billed %v", log.billed)
	}
}
