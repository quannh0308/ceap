package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
)

func countPage(values ...string) *athena.GetQueryResultsOutput {
	header := textRow(aws.String("_col0"))
	row := types.Row{}
	for _, v := range values {
		row.Data = append(row.Data, types.Datum{VarCharValue: aws.String(v)})
	}
	return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{Rows: []types.Row{header, row}}}
}

func TestAthenaRuleCounterCountsAllRulesInOneQuery(t *testing.T) {
	fake := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded}, pages: []*athena.GetQueryResultsOutput{countPage("100", "7", "0")}}
	rows, matches, err := NewAthenaRuleCounter(fake, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "online_retail", Version: 2}, []string{"quantity < 0", "price > 1"})
	if err != nil || rows != 100 || matches[0] != 7 || matches[1] != 0 {
		t.Fatalf("rows %d matches %v err %v", rows, matches, err)
	}
	q := aws.ToString(fake.start.QueryString)
	if !strings.Contains(q, `count(*), count_if(quantity < 0), count_if(price > 1) FROM "cat"."ceap"."ds_online_retail"`) || fake.start.ExecutionParameters[0] != "2" {
		t.Fatalf("query %s", q)
	}
}

type failFirstAthena struct {
	fakeAthena
}

func (f *failFirstAthena) GetQueryExecution(context.Context, *athena.GetQueryExecutionInput, ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	state := types.QueryExecutionStateSucceeded
	if strings.Contains(aws.ToString(f.start.QueryString), "bad") {
		state = types.QueryExecutionStateFailed
	}
	status := &types.QueryExecutionStatus{State: state, StateChangeReason: aws.String("type error")}
	return &athena.GetQueryExecutionOutput{QueryExecution: &types.QueryExecution{Status: status}}, nil
}

func TestAthenaRuleCounterMarksARuleThatFailsAlone(t *testing.T) {
	fake := &failFirstAthena{fakeAthena: fakeAthena{pages: []*athena.GetQueryResultsOutput{countPage("100", "7")}}}
	rows, matches, err := NewAthenaRuleCounter(fake, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "dd", Version: 1}, []string{"quantity < 0", "bad > 1"})
	if err != nil || rows != 100 || matches[0] != 7 || matches[1] != -1 {
		t.Fatalf("rows %d matches %v err %v", rows, matches, err)
	}
}

func TestAthenaRuleCounterErrors(t *testing.T) {
	bad := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded}, pages: []*athena.GetQueryResultsOutput{countPage("x", "1")}}
	if _, _, err := NewAthenaRuleCounter(bad, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "dd"}, []string{"a > 1"}); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("err %v", err)
	}
	short := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded}, pages: []*athena.GetQueryResultsOutput{countPage("1")}}
	if _, _, err := NewAthenaRuleCounter(short, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "dd"}, []string{"a > 1"}); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("err %v", err)
	}
	if _, _, err := NewAthenaRuleCounter(&fakeAthena{}, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "Bad ID"}, []string{"a > 1"}); err == nil {
		t.Fatal("want id error")
	}
	start := &fakeAthena{startErr: errors.New("boom")}
	if _, _, err := NewAthenaRuleCounter(start, "wg", "cat", noSleep).CountMatches(context.Background(), Dataset{ID: "dd"}, []string{"a > 1"}); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("err %v", err)
	}
}
