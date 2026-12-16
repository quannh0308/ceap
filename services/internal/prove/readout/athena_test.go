package readout

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
)

type fakeAthena struct {
	starts  []*athena.StartQueryExecutionInput
	pages   [][][]string
	state   types.QueryExecutionState
	polls   int
	err     error
	scanned int64
}

func (f *fakeAthena) StartQueryExecution(_ context.Context, in *athena.StartQueryExecutionInput, _ ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error) {
	f.starts = append(f.starts, in)
	return &athena.StartQueryExecutionOutput{QueryExecutionId: aws.String("q1")}, f.err
}

func (f *fakeAthena) GetQueryExecution(_ context.Context, _ *athena.GetQueryExecutionInput, _ ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	f.polls++
	state := f.state
	if state == "" {
		state = types.QueryExecutionStateSucceeded
		if f.polls == 1 {
			state = types.QueryExecutionStateRunning
		}
	}
	return &athena.GetQueryExecutionOutput{QueryExecution: &types.QueryExecution{
		Status:     &types.QueryExecutionStatus{State: state, StateChangeReason: aws.String("bad")},
		Statistics: &types.QueryExecutionStatistics{DataScannedInBytes: aws.Int64(f.scanned)},
	}}, nil
}

func (f *fakeAthena) GetQueryResults(_ context.Context, in *athena.GetQueryResultsInput, _ ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error) {
	page := 0
	if in.NextToken != nil {
		page = 1
	}
	out := &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{}}
	for _, cells := range f.pages[page] {
		row := types.Row{}
		for _, c := range cells {
			row.Data = append(row.Data, types.Datum{VarCharValue: aws.String(c)})
		}
		out.ResultSet.Rows = append(out.ResultSet.Rows, row)
	}
	if page+1 < len(f.pages) {
		out.NextToken = aws.String("next")
	}
	return out, nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func TestAthenaRunnerUsesTheCatalogAndPositionalParameters(t *testing.T) {
	fake := &fakeAthena{pages: [][][]string{{{"h"}, {"treated", "40"}}, {{"holdout", "4"}}}}
	rows, err := NewAthenaRunner(fake, "ceap-dev", "s3tablescatalog/ceap-dev-tables", noSleep).RunQuery(context.Background(), "SELECT ?", []string{"'x'"})
	if err != nil || len(rows) != 2 || rows[1][0] != "holdout" {
		t.Fatalf("rows %v, err %v", rows, err)
	}
	in := fake.starts[0]
	if aws.ToString(in.QueryExecutionContext.Catalog) != "s3tablescatalog/ceap-dev-tables" || in.ExecutionParameters[0] != "'x'" {
		t.Fatalf("start %+v", in)
	}
}

func TestAthenaRunnerErrors(t *testing.T) {
	cases := []struct {
		name string
		fake *fakeAthena
		want error
	}{
		{"start fails", &fakeAthena{err: errors.New("boom")}, ErrQueryFailed},
		{"query fails", &fakeAthena{state: types.QueryExecutionStateFailed}, ErrQueryFailed},
		{"slow query", &fakeAthena{state: types.QueryExecutionStateRunning}, ErrPending},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewAthenaRunner(tc.fake, "w", "c", noSleep).RunQuery(context.Background(), "SELECT 1", nil)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), "readout") {
				t.Fatalf("err %v", err)
			}
		})
	}
	cancelled := func(context.Context, time.Duration) error { return context.Canceled }
	_, err := NewAthenaRunner(&fakeAthena{state: types.QueryExecutionStateRunning}, "w", "c", cancelled).RunQuery(context.Background(), "SELECT 1", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}
