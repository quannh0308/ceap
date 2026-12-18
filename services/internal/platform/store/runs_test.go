package store

import (
	"context"
	"errors"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type pagedDynamo struct {
	fakeDynamo
	pages   [][]map[string]types.AttributeValue
	queries []*dynamodb.QueryInput
}

func (f *pagedDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.queries = append(f.queries, in)
	if f.err != nil {
		return nil, f.err
	}
	page := len(f.queries) - 1
	out := &dynamodb.QueryOutput{Items: f.pages[page]}
	if page+1 < len(f.pages) {
		out.LastEvaluatedKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "next"}}
	}
	return out, nil
}

var started = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func sampleRun() Run {
	return Run{
		RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2E", ProgramID: "catalog-fill", Mode: ModeDryRun, Status: StatusRunning,
		RunDay: "2026-12-09", ProgramVersion: 3, DatasetVersion: 1, DatasetRows: 4000, StartedAt: started,
	}
}

func readS(item map[string]types.AttributeValue, key string) string {
	v, _ := item[key].(*types.AttributeValueMemberS)
	if v == nil {
		return ""
	}
	return v.Value
}

func TestPutRunThenGetRunByTheIndex(t *testing.T) {
	fake := &fakeDynamo{}
	runs := NewRuns(fake, "ceap-dev-state")
	if err := runs.PutRun(context.Background(), sampleRun()); err != nil {
		t.Fatal(err)
	}
	keys := []string{readS(fake.put.Item, "pk"), readS(fake.put.Item, "sk"), readS(fake.put.Item, "gsi1pk"), readS(fake.put.Item, "gsi1sk")}
	if diff := cmp.Diff([]string{"PROGRAM#catalog-fill", "RUN#01JF3Q8M6Y4K2T9W0B5N7C1D2E", "RUN#01JF3Q8M6Y4K2T9W0B5N7C1D2E", "RUN"}, keys); diff != "" {
		t.Fatalf("keys (-want +got):\n%s", diff)
	}
	stored := fake.put.Item
	stored["finishedAt"] = &types.AttributeValueMemberS{Value: "2026-12-09T10:03:12.345Z"}
	fake.items = []map[string]types.AttributeValue{stored}
	got, err := runs.GetRun(context.Background(), "01JF3Q8M6Y4K2T9W0B5N7C1D2E")
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.query.IndexName) != "gsi1" {
		t.Fatalf("index = %q", aws.ToString(fake.query.IndexName))
	}
	want := sampleRun()
	want.FinishedAt = time.Date(2026, 12, 9, 10, 3, 12, 345_000_000, time.UTC)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("run (-want +got):\n%s", diff)
	}
}

func TestRunErrors(t *testing.T) {
	ctx := context.Background()
	taken := NewRuns(&fakeDynamo{putError: &types.ConditionalCheckFailedException{}}, "t")
	if err := taken.PutRun(ctx, sampleRun()); !errors.Is(err, ErrRunExists) {
		t.Fatalf("put taken: %v", err)
	}
	if err := NewRuns(&fakeDynamo{putError: errBoom}, "t").PutRun(ctx, sampleRun()); !errors.Is(err, errBoom) {
		t.Fatalf("put: %v", err)
	}
	if _, err := NewRuns(&fakeDynamo{}, "t").GetRun(ctx, "x"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("get missing: %v", err)
	}
	if _, err := NewRuns(&fakeDynamo{err: errBoom}, "t").GetRun(ctx, "x"); !errors.Is(err, errBoom) {
		t.Fatalf("get: %v", err)
	}
	bad := map[string]types.AttributeValue{"startedAt": &types.AttributeValueMemberS{Value: "yesterday"}}
	if _, err := NewRuns(&fakeDynamo{items: []map[string]types.AttributeValue{bad}}, "t").GetRun(ctx, "x"); err == nil {
		t.Fatal("bad startedAt decoded")
	}
	bad = map[string]types.AttributeValue{"startedAt": &types.AttributeValueMemberS{Value: "2026-12-09T10:00:00Z"}, "finishedAt": &types.AttributeValueMemberS{Value: "soon"}}
	if _, err := NewRuns(&fakeDynamo{items: []map[string]types.AttributeValue{bad}}, "t").GetRun(ctx, "x"); err == nil {
		t.Fatal("bad finishedAt decoded")
	}
}

func encodeRun(t *testing.T, r Run) map[string]types.AttributeValue {
	t.Helper()
	fake := &fakeDynamo{}
	if err := NewRuns(fake, "t").PutRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return fake.put.Item
}

func TestUpdateRunStatusStoresThePreviewAndTheError(t *testing.T) {
	fake := &fakeDynamo{items: []map[string]types.AttributeValue{encodeRun(t, sampleRun())}}
	runs := NewRuns(fake, "t")
	preview := &chooser.Preview{GapsFound: 61, Proposed: map[string]int{"auto_fill": 50}, Cost: chooser.PreviewCost{USD: 0.04}}
	if err := runs.UpdateRunStatus(context.Background(), sampleRun().RunID, "running", preview, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(fake.update.UpdateExpression); got != "SET #s = :s, preview = :p" {
		t.Fatalf("update = %q", got)
	}
	if readS(fake.update.Key, "pk") != "PROGRAM#catalog-fill" || readS(fake.update.Key, "sk") != "RUN#"+sampleRun().RunID {
		t.Fatalf("key = %v", fake.update.Key)
	}
	stored := encodeRun(t, sampleRun())
	stored["preview"] = fake.update.ExpressionAttributeValues[":p"]
	fake.items = []map[string]types.AttributeValue{stored}
	got, err := runs.GetRun(context.Background(), sampleRun().RunID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(preview, got.Preview); diff != "" {
		t.Fatalf("preview (-want +got):\n%s", diff)
	}
	if err := runs.UpdateRunStatus(context.Background(), sampleRun().RunID, "failed", nil, "too_many_gaps", "too many"); err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(fake.update.UpdateExpression); got != "SET #s = :s, errorCode = :c, errorMessage = :m" {
		t.Fatalf("update = %q", got)
	}
	fake.updateErr = errBoom
	if err := runs.UpdateRunStatus(context.Background(), sampleRun().RunID, "failed", nil, "", ""); !errors.Is(err, errBoom) {
		t.Fatalf("update: %v", err)
	}
	if err := NewRuns(&fakeDynamo{}, "t").UpdateRunStatus(context.Background(), "x", "failed", nil, "", ""); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func TestListDatasetVersionsReadsEveryPageNewestFirst(t *testing.T) {
	first, second := sample(), sample()
	second.Version = 11
	encode := func(d dataset.Dataset) map[string]types.AttributeValue {
		fake := &fakeDynamo{}
		if err := NewDatasets(fake, "t").PutDatasetVersion(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		return fake.put.Item
	}
	fake := &pagedDynamo{pages: [][]map[string]types.AttributeValue{{encode(first)}, {encode(second)}}}
	got, err := NewDatasets(fake, "t").ListDatasetVersions(context.Background(), "online_retail")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != 12 || got[1].Version != 11 || aws.ToBool(fake.queries[0].ScanIndexForward) {
		t.Fatalf("versions %+v", got)
	}
	bad := map[string]types.AttributeValue{"sk": &types.AttributeValueMemberS{Value: "VERSION#x"}}
	for _, f := range []*pagedDynamo{{fakeDynamo: fakeDynamo{err: errBoom}}, {pages: [][]map[string]types.AttributeValue{{bad}}}} {
		if _, err := NewDatasets(f, "t").ListDatasetVersions(context.Background(), "online_retail"); err == nil {
			t.Fatal("no error")
		}
	}
}

func TestHasApprovedRunPagesUntilAMatch(t *testing.T) {
	match := map[string]types.AttributeValue{"sk": &types.AttributeValueMemberS{Value: "RUN#r2"}}
	tests := []struct {
		name  string
		pages [][]map[string]types.AttributeValue
		want  bool
	}{
		{"second page", [][]map[string]types.AttributeValue{nil, {match}}, true},
		{"none", [][]map[string]types.AttributeValue{nil, nil}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &pagedDynamo{pages: tt.pages}
			got, err := NewRuns(fake, "t").HasApprovedRun(context.Background(), "fraud-check")
			if err != nil || got != tt.want || *fake.queries[0].FilterExpression != "attribute_exists(approvedBy) AND #m = :live" {
				t.Fatalf("got %v err %v", got, err)
			}
		})
	}
	failing := &pagedDynamo{fakeDynamo: fakeDynamo{err: errors.New("boom")}}
	if _, err := NewRuns(failing, "t").HasApprovedRun(context.Background(), "fraud-check"); err == nil {
		t.Fatal("want an error")
	}
}

func TestARunSumsItsGateCostsActualOverEstimate(t *testing.T) {
	actual := 0.2
	raw, err := attributevalue.MarshalMap(runItem{RunID: "r1", StartedAt: "2026-12-18T09:00:00Z",
		Costs: map[string]costItem{"gaps": {Estimate: 0.5, Actual: &actual}, "send": {Estimate: 0.05}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := convertRunItem(raw)
	if err != nil || !r.HasCost || r.CostUSD < 0.2499 || r.CostUSD > 0.2501 {
		t.Fatalf("run %+v %v", r, err)
	}
}
