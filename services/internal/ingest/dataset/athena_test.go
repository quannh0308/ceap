package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/google/go-cmp/cmp"
)

type fakeAthena struct {
	start    *athena.StartQueryExecutionInput
	startErr error
	states   []types.QueryExecutionState
	polls    int
	pollErr  error
	pages    []*athena.GetQueryResultsOutput
	page     int
	pageErr  error
}

func (f *fakeAthena) StartQueryExecution(_ context.Context, in *athena.StartQueryExecutionInput, _ ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error) {
	f.start = in
	return &athena.StartQueryExecutionOutput{QueryExecutionId: aws.String("q-1")}, f.startErr
}

func (f *fakeAthena) GetQueryExecution(context.Context, *athena.GetQueryExecutionInput, ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	state := f.states[min(f.polls, len(f.states)-1)]
	f.polls++
	status := &types.QueryExecutionStatus{State: state, StateChangeReason: aws.String("reason")}
	return &athena.GetQueryExecutionOutput{QueryExecution: &types.QueryExecution{Status: status}}, f.pollErr
}

func (f *fakeAthena) GetQueryResults(context.Context, *athena.GetQueryResultsInput, ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error) {
	if f.pageErr != nil {
		return nil, f.pageErr
	}
	out := f.pages[f.page]
	f.page++
	return out, nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func textRow(values ...*string) types.Row {
	row := types.Row{}
	for _, v := range values {
		row.Data = append(row.Data, types.Datum{VarCharValue: v})
	}
	return row
}

func profileRow(name, top string, mean *string, charts ...*string) types.Row {
	row := textRow(aws.String(name), aws.String("string"), aws.String("3000"), aws.String("61"),
		aws.String("2939"), aws.String("412"), aws.String("A"), aws.String("Z"), mean, aws.String(top))
	for len(charts) < 3 {
		charts = append(charts, nil)
	}
	return textRow(append(rowValues(row), charts...)...)
}

func rowValues(row types.Row) []*string {
	values := make([]*string, len(row.Data))
	for i, d := range row.Data {
		values[i] = d.VarCharValue
	}
	return values
}

func twoPages() []*athena.GetQueryResultsOutput {
	header := textRow(aws.String("column_name"))
	return []*athena.GetQueryResultsOutput{
		{ResultSet: &types.ResultSet{Rows: []types.Row{header, profileRow("description", `[{"value":"WHITE","count":38}]`, nil, nil, aws.String(`[{"day":"2010-12-01","count":7}]`))}}, NextToken: aws.String("t")},
		{ResultSet: &types.ResultSet{Rows: []types.Row{profileRow("price", "", aws.String("3.5"), aws.String(`{"low":1,"high":9,"counts":[4,5],"below":1,"above":2,"empty":0}`), nil, aws.String("Top values and charts are estimates"))}}},
	}
}

func TestAthenaProfileReaderReadsAllPages(t *testing.T) {
	fake := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateRunning, types.QueryExecutionStateSucceeded}, pages: twoPages()}
	got, err := NewAthenaProfileReader(fake, "ceap-dev", "s3tablescatalog/ceap-dev-tables", noSleep).ReadProfile(context.Background(), "online_retail", 3)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"'online_retail'", "3"}, fake.start.ExecutionParameters); diff != "" {
		t.Fatalf("parameters mismatch (-want +got):\n%s", diff)
	}
	if aws.ToString(fake.start.WorkGroup) != "ceap-dev" || !strings.Contains(aws.ToString(fake.start.QueryString), `"s3tablescatalog/ceap-dev-tables"."ceap"."profiles"`) {
		t.Fatalf("start = %+v", fake.start)
	}
	mean := 3.5
	want := []ColumnProfile{
		{Name: "description", Type: "string", RowCount: 3000, NullCount: 61, NonNullCount: 2939, DistinctCount: 412,
			Min: aws.String("A"), Max: aws.String("Z"), TopValues: []TopValue{{Value: "WHITE", Count: 38}},
			Charts: &Charts{RowsPerDay: []DayCount{{Day: "2010-12-01", Count: 7}}}},
		{Name: "price", Type: "string", RowCount: 3000, NullCount: 61, NonNullCount: 2939, DistinctCount: 412,
			Min: aws.String("A"), Max: aws.String("Z"), Mean: &mean, TopValues: []TopValue{},
			Charts: &Charts{Histogram: &Histogram{Low: 1, High: 9, Counts: []int64{4, 5}, Below: 1, Above: 2}}, EstimateNote: "Top values and charts are estimates"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("profile mismatch (-want +got):\n%s", diff)
	}
}

func TestAthenaProfileReaderErrors(t *testing.T) {
	boom := errors.New("boom")
	succeeded := []types.QueryExecutionState{types.QueryExecutionStateSucceeded}
	badRow := []*athena.GetQueryResultsOutput{{ResultSet: &types.ResultSet{Rows: []types.Row{textRow(), textRow(aws.String("x"))}}}}
	tests := []struct {
		name string
		fake *fakeAthena
	}{
		{"start fails", &fakeAthena{startErr: boom}},
		{"poll fails", &fakeAthena{states: succeeded, pollErr: boom}},
		{"query failed", &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateFailed}}},
		{"never finishes", &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateRunning}}},
		{"results fail", &fakeAthena{states: succeeded, pageErr: boom}},
		{"short row", &fakeAthena{states: succeeded, pages: badRow}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewAthenaProfileReader(tt.fake, "w", "c", noSleep).ReadProfile(context.Background(), "online_retail", 1)
			if !errors.Is(err, ErrQueryFailed) {
				t.Fatalf("err = %v, want ErrQueryFailed", err)
			}
		})
	}
}

func TestAthenaProfileReaderStopsWhenSleepFails(t *testing.T) {
	fake := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateQueued}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewAthenaProfileReader(fake, "w", "c", SleepContext).ReadProfile(ctx, "online_retail", 1)
	if !errors.Is(err, context.Canceled) || fake.polls != 1 {
		t.Fatalf("err = %v polls = %d", err, fake.polls)
	}
}

func TestAthenaProfileReaderRejectsBadID(t *testing.T) {
	if _, err := NewAthenaProfileReader(&fakeAthena{}, "w", "c", noSleep).ReadProfile(context.Background(), "x'; DROP", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestParseProfileRowRejectsBadValues(t *testing.T) {
	tests := []struct {
		name string
		row  types.Row
	}{
		{"bad count", textRow(aws.String("c"), aws.String("t"), aws.String("x"), nil, nil, nil, nil, nil, nil, nil)},
		{"bad mean", profileRow("c", "", aws.String("abc"))},
		{"bad top values", profileRow("c", "{", nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseProfileRow(tt.row); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestSleepContextWaits(t *testing.T) {
	if err := SleepContext(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}
