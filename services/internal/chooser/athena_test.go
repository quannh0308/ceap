package chooser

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

func TestReadCountsSplitsTotalsAndReasons(t *testing.T) {
	fake := &fakeAthena{scanned: 1024, pages: [][][]string{
		{{"_col0", "_col1", "_col2"}, {"all", "61", "60"}},
		{{"exclude:discontinued", "11", "11"}},
	}}
	got, scanned, err := NewAthenaGapReader(fake, "ceap-dev", "s3tablescatalog/ceap-dev-tables", noSleep).ReadCounts(context.Background(), testRun)
	if err != nil {
		t.Fatal(err)
	}
	want := Counts{Gaps: 61, Subjects: 60, NotEligible: map[string]int{"exclude:discontinued": 11}}
	if diff := cmp.Diff(want, got); diff != "" || scanned != 1024 {
		t.Fatalf("counts (-want +got):\n%s scanned %d", diff, scanned)
	}
	start := fake.starts[0]
	if !strings.Contains(aws.ToString(start.QueryString), `FROM "s3tablescatalog/ceap-dev-tables"."ceap"."gaps"`) || aws.ToString(start.WorkGroup) != "ceap-dev" {
		t.Fatalf("query = %s", aws.ToString(start.QueryString))
	}
	params := []string{"'catalog-fill'", "'2026-12-09'", "'01JF3Q8M6Y4K2T9W0B5N7C1D2E'"}
	if diff := cmp.Diff(append(params, params...), start.ExecutionParameters); diff != "" {
		t.Fatalf("params (-want +got):\n%s", diff)
	}
}

func TestReadEligibleGapsAndSample(t *testing.T) {
	fake := &fakeAthena{pages: [][][]string{{{"h"}, {"g1", "s1", "description", "", "true"}, {"g2", "s2", "description", "d", "false"}}}}
	reader := NewAthenaGapReader(fake, "w", "c", noSleep)
	got, _, err := reader.ReadEligibleGaps(context.Background(), testRun)
	if err != nil {
		t.Fatal(err)
	}
	want := []Gap{{GapID: "g1", Subject: "s1", Field: "description", Eligible: true}, {GapID: "g2", Subject: "s2", Field: "description", Detail: "d"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("gaps (-want +got):\n%s", diff)
	}
	if !strings.HasSuffix(aws.ToString(fake.starts[0].QueryString), "AND eligible ORDER BY score DESC NULLS LAST, gap_id LIMIT 100000") {
		t.Fatalf("query = %s", aws.ToString(fake.starts[0].QueryString))
	}
	if _, _, err := reader.ReadSample(context.Background(), testRun); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(aws.ToString(fake.starts[1].QueryString), "run_id = ? ORDER BY gap_id LIMIT 20") {
		t.Fatalf("query = %s", aws.ToString(fake.starts[1].QueryString))
	}
}

func TestGapQueryErrors(t *testing.T) {
	bad := testRun
	bad.RunID = "x' OR 1=1"
	cases := []struct {
		name string
		fake *fakeAthena
		run  RunRef
	}{
		{"bad run id", &fakeAthena{}, bad},
		{"start fails", &fakeAthena{err: errors.New("boom")}, testRun},
		{"query fails", &fakeAthena{state: types.QueryExecutionStateFailed}, testRun},
		{"never finishes", &fakeAthena{state: types.QueryExecutionStateRunning}, testRun},
		{"short row", &fakeAthena{pages: [][][]string{{{"h"}, {"all", "1"}}}}, testRun},
		{"bad count", &fakeAthena{pages: [][][]string{{{"h"}, {"all", "x", "1"}}}}, testRun},
		{"bad subjects", &fakeAthena{pages: [][][]string{{{"h"}, {"all", "1", "x"}}}}, testRun},
		{"bad reason count", &fakeAthena{pages: [][][]string{{{"h"}, {"cooldown", "x", "1"}}}}, testRun},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := NewAthenaGapReader(tc.fake, "w", "c", noSleep).ReadCounts(context.Background(), tc.run)
			if !errors.Is(err, ErrQueryFailed) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	short := &fakeAthena{pages: [][][]string{{{"h"}, {"g1"}}}}
	if _, _, err := NewAthenaGapReader(short, "w", "c", noSleep).ReadSample(context.Background(), testRun); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("short gap row: %v", err)
	}
	if _, _, err := NewAthenaGapReader(&fakeAthena{}, "w", "c", noSleep).ReadSample(context.Background(), bad); !errors.Is(err, ErrQueryFailed) {
		t.Fatalf("bad run: %v", err)
	}
	stop := func(context.Context, time.Duration) error { return context.Canceled }
	if _, _, err := NewAthenaGapReader(&fakeAthena{}, "w", "c", stop).ReadSample(context.Background(), testRun); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestQueryRowsReturnsRowsWithoutTheHeader(t *testing.T) {
	fake := &fakeAthena{pages: [][][]string{{{"h1", "h2"}, {"a", "1"}}}}
	got, err := NewAthenaGapReader(fake, "w", "c", noSleep).QueryRows(context.Background(), "SELECT 1", []string{"'x'"})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([][]string{{"a", "1"}}, got); diff != "" {
		t.Fatalf("rows (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"'x'"}, fake.starts[0].ExecutionParameters); diff != "" {
		t.Fatalf("params (-want +got):\n%s", diff)
	}
}
