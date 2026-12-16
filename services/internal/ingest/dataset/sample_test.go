package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/google/go-cmp/cmp"
)

func samplePages() []*athena.GetQueryResultsOutput {
	header := textRow(aws.String("stock_code"), aws.String("_ingest_day"), aws.String("price"), aws.String("_dataset_version"))
	first := textRow(aws.String("85123A"), aws.String("2026-12-10"), aws.String("2.55"), aws.String("2"))
	second := textRow(aws.String("22142"), nil)
	return []*athena.GetQueryResultsOutput{
		{ResultSet: &types.ResultSet{Rows: []types.Row{header, first}}, NextToken: aws.String("next")},
		{ResultSet: &types.ResultSet{Rows: []types.Row{second}}},
	}
}

func TestAthenaRowSamplerReadsVisibleColumns(t *testing.T) {
	fake := &fakeAthena{states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded}, pages: samplePages()}
	d := Dataset{ID: "online_retail", Version: 2, RowCount: 100000}
	got, err := NewAthenaRowSampler(fake, "ceap-dev", "123:s3tablescatalog/t", noSleep).SampleRows(context.Background(), d, 20)
	if err != nil {
		t.Fatal(err)
	}
	want := Sample{Columns: []string{"stock_code", "price"}, Rows: [][]string{{"85123A", "2.55"}, {"22142", ""}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("sample (-want +got):\n%s", diff)
	}
	wantQuery := `SELECT * FROM "123:s3tablescatalog/t"."ceap"."ds_online_retail__sample" WHERE _dataset_version = ? LIMIT 20`
	if q := aws.ToString(fake.start.QueryString); q != wantQuery {
		t.Fatalf("query = %s", q)
	}
	if diff := cmp.Diff([]string{"2"}, fake.start.ExecutionParameters); diff != "" || aws.ToString(fake.start.WorkGroup) != "ceap-dev" {
		t.Fatalf("parameters = %v, workgroup %v", fake.start.ExecutionParameters, fake.start.WorkGroup)
	}
}

func sizePage(bytes string) *athena.GetQueryResultsOutput {
	return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{Rows: []types.Row{textRow(aws.String("size")), textRow(aws.String(bytes))}}}
}

func TestAVersionWithNoSampleTableSamplesTheTableOnlyUnder1GiB(t *testing.T) {
	states := []types.QueryExecutionState{types.QueryExecutionStateFailed, types.QueryExecutionStateSucceeded}
	fake := &fakeAthena{states: states, pages: append([]*athena.GetQueryResultsOutput{sizePage("52000000")}, samplePages()...)}
	d := Dataset{ID: "online_retail", Version: 2, RowCount: 100000}
	got, err := NewAthenaRowSampler(fake, "ceap-dev", "c", noSleep).SampleRows(context.Background(), d, 20)
	if err != nil || len(got.Rows) != 2 || !strings.Contains(aws.ToString(fake.start.QueryString), "TABLESAMPLE BERNOULLI(2.0000)") {
		t.Fatalf("fallback %+v %v %s", got, err, aws.ToString(fake.start.QueryString))
	}
	fake = &fakeAthena{states: states, pages: []*athena.GetQueryResultsOutput{sizePage("2000000000")}}
	if _, err := NewAthenaRowSampler(fake, "ceap-dev", "c", noSleep).SampleRows(context.Background(), d, 20); !errors.Is(err, ErrQueryFailed) || !strings.Contains(err.Error(), "no sample table") {
		t.Fatalf("over 1 GiB: %v", err)
	}
	if _, err := NewAthenaRowSampler(&fakeAthena{states: states}, "w", "c", noSleep).SampleRows(context.Background(), d, 500); err == nil {
		t.Fatal("a sample over 100 rows is refused")
	}
}

func TestChooseSamplePercent(t *testing.T) {
	for rows, want := range map[int64]float64{0: 100, 1000: 100, 2000: 100, 4000: 50, 1_000_000: 0.2} {
		if got := ChooseSamplePercent(rows); got != want {
			t.Fatalf("ChooseSamplePercent(%d) = %v, want %v", rows, got, want)
		}
	}
}

func TestAthenaRowSamplerErrors(t *testing.T) {
	boom := errors.New("boom")
	failed := []types.QueryExecutionState{types.QueryExecutionStateFailed}
	ok := []types.QueryExecutionState{types.QueryExecutionStateSucceeded}
	tests := []struct {
		name string
		fake *fakeAthena
		id   string
		want error
	}{
		{"bad id", &fakeAthena{}, "Bad", ErrInvalid},
		{"start fails", &fakeAthena{startErr: boom, states: ok}, "retail", ErrQueryFailed},
		{"query fails", &fakeAthena{states: failed}, "retail", ErrQueryFailed},
		{"results fail", &fakeAthena{states: ok, pageErr: boom}, "retail", ErrQueryFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewAthenaRowSampler(tt.fake, "w", "c", noSleep).SampleRows(context.Background(), Dataset{ID: tt.id, Version: 1}, 20)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAthenaRowSamplerReturnsAnEmptySample(t *testing.T) {
	fake := &fakeAthena{
		states: []types.QueryExecutionState{types.QueryExecutionStateSucceeded},
		pages:  []*athena.GetQueryResultsOutput{{ResultSet: &types.ResultSet{}}},
	}
	got, err := NewAthenaRowSampler(fake, "w", "c", noSleep).SampleRows(context.Background(), Dataset{ID: "retail", Version: 1}, 20)
	if err != nil || len(got.Rows) != 0 {
		t.Fatalf("sample = %+v, err = %v", got, err)
	}
}
