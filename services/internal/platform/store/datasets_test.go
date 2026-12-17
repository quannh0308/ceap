package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type fakeDynamo struct {
	items     []map[string]types.AttributeValue
	err       error
	query     *dynamodb.QueryInput
	put       *dynamodb.PutItemInput
	putError  error
	get       *dynamodb.GetItemInput
	item      map[string]types.AttributeValue
	update    *dynamodb.UpdateItemInput
	updateErr error
	updateOut map[string]types.AttributeValue
	tx        *dynamodb.TransactWriteItemsInput
	txErr     error
}

func (f *fakeDynamo) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	f.tx = in
	return &dynamodb.TransactWriteItemsOutput{}, f.txErr
}

func (f *fakeDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.get = in
	return &dynamodb.GetItemOutput{Item: f.item}, f.err
}

func (f *fakeDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.update = in
	return &dynamodb.UpdateItemOutput{Attributes: f.updateOut}, f.updateErr
}

func (f *fakeDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.query = in
	return &dynamodb.QueryOutput{Items: f.items}, f.err
}

func (f *fakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.put = in
	return &dynamodb.PutItemOutput{}, f.putError
}

var created = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

func sample() dataset.Dataset {
	return dataset.Dataset{
		ID: "online_retail", Version: 12, Format: dataset.FormatCSV, FileName: "online_retail.csv",
		Status: dataset.StatusReady, Table: "ceap.ds_online_retail", RowCount: 3000, ColumnCount: 8,
		CreatedAt: created, UpdatedAt: created.Add(time.Minute), Schema: dataset.Schema{Status: dataset.SchemaNone},
	}
}

func TestPutThenGetRoundTrips(t *testing.T) {
	fake := &fakeDynamo{}
	repo := NewDatasets(fake, "ceap-dev-state")
	if err := repo.PutDatasetVersion(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.put.ConditionExpression) != "attribute_not_exists(pk)" {
		t.Fatalf("condition = %q", aws.ToString(fake.put.ConditionExpression))
	}
	sk := fake.put.Item["sk"].(*types.AttributeValueMemberS).Value
	if sk != "VERSION#000012" {
		t.Fatalf("sk = %q", sk)
	}
	fake.items = []map[string]types.AttributeValue{fake.put.Item}
	got, err := repo.GetLatestDataset(context.Background(), "online_retail")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(sample(), got); diff != "" {
		t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestGetLatestQueriesNewestFirst(t *testing.T) {
	fake := &fakeDynamo{}
	_, err := NewDatasets(fake, "ceap-dev-state").GetLatestDataset(context.Background(), "online_retail")
	if !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	q := fake.query
	pk := q.ExpressionAttributeValues[":pk"].(*types.AttributeValueMemberS).Value
	if pk != "DATASET#online_retail" || aws.ToBool(q.ScanIndexForward) || aws.ToInt32(q.Limit) != 1 {
		t.Fatalf("query = %+v", q)
	}
}

func TestGetLatestReadsStepFunctionsTimestamps(t *testing.T) {
	item := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "DATASET#d"}, "sk": &types.AttributeValueMemberS{Value: "VERSION#000002"},
		"status": &types.AttributeValueMemberS{Value: "FAILED"}, "reason": &types.AttributeValueMemberS{Value: "no data rows"},
		"checksSkipped": &types.AttributeValueMemberS{Value: "the checks did not run: Glue busy"},
		"skipped": &types.AttributeValueMemberL{Value: []types.AttributeValue{&types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
			"step": &types.AttributeValueMemberS{Value: "checks"}, "reason": &types.AttributeValueMemberS{Value: "the checks did not run: Glue busy"}}}}},
		"createdAt": &types.AttributeValueMemberS{Value: "2026-12-10T10:00:00Z"},
		"updatedAt": &types.AttributeValueMemberS{Value: "2026-12-10T10:03:00.123Z"},
	}
	got, err := NewDatasets(&fakeDynamo{items: []map[string]types.AttributeValue{item}}, "t").GetLatestDataset(context.Background(), "d")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || got.Status != dataset.StatusFailed || got.Reason != "no data rows" || got.ChecksSkipped != "the checks did not run: Glue busy" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Skipped) != 1 || got.Skipped[0] != (dataset.Skip{Step: "checks", Reason: "the checks did not run: Glue busy"}) {
		t.Fatalf("skipped %+v", got.Skipped)
	}
	if got.Costs != nil || got.Refusal != nil {
		t.Fatalf("no costs: %+v %+v", got.Costs, got.Refusal)
	}
}

func TestADatasetVersionReadsItsStepCostsAndRefusal(t *testing.T) {
	n := func(v string) types.AttributeValue { return &types.AttributeValueMemberN{Value: v} }
	m := func(v map[string]types.AttributeValue) types.AttributeValue {
		return &types.AttributeValueMemberM{Value: v}
	}
	item := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "DATASET#d"}, "sk": &types.AttributeValueMemberS{Value: "VERSION#000001"},
		"status":    &types.AttributeValueMemberS{Value: "FAILED"},
		"createdAt": &types.AttributeValueMemberS{Value: "2026-12-10T10:00:00Z"}, "updatedAt": &types.AttributeValueMemberS{Value: "2026-12-10T10:00:00Z"},
		"costs": m(map[string]types.AttributeValue{
			"profile": m(map[string]types.AttributeValue{"estimateUsd": n("0.44")}),
			"ingest":  m(map[string]types.AttributeValue{"estimateUsd": n("0.44"), "actualUsd": n("0.031533"), "reservation": &types.AttributeValueMemberS{Value: "r"}}),
		}),
		"refusal": m(map[string]types.AttributeValue{"step": &types.AttributeValueMemberS{Value: "checks"}, "unit": &types.AttributeValueMemberS{Value: "u_fraud"},
			"unitName": &types.AttributeValueMemberS{Value: "Fraud"}, "limitUsd": n("0.3"), "usedUsd": n("0.1"), "estimateUsd": n("0.44"),
			"message": &types.AttributeValueMemberS{Value: "checks did not start"}}),
	}
	got, err := NewDatasets(&fakeDynamo{items: []map[string]types.AttributeValue{item}}, "t").GetLatestDataset(context.Background(), "d")
	if err != nil {
		t.Fatal(err)
	}
	want := []dataset.StepCost{{Step: "ingest", Estimate: 0.44, Actual: 0.031533, HasActual: true}, {Step: "profile", Estimate: 0.44}}
	if len(got.Costs) != 2 || got.Costs[0] != want[0] || got.Costs[1] != want[1] {
		t.Fatalf("costs %+v", got.Costs)
	}
	if r := got.Refusal; r == nil || r.Unit != "u_fraud" || r.Limit != 0.3 || r.Estimate != 0.44 {
		t.Fatalf("refusal %+v", r)
	}
}

func TestDatasetErrors(t *testing.T) {
	boom := errors.New("boom")
	bad := map[string]types.AttributeValue{"sk": &types.AttributeValueMemberS{Value: "VERSION#x"}}
	badTime := map[string]types.AttributeValue{
		"sk": &types.AttributeValueMemberS{Value: "VERSION#000001"}, "createdAt": &types.AttributeValueMemberS{Value: "x"},
	}
	badUpdated := map[string]types.AttributeValue{
		"sk":        &types.AttributeValueMemberS{Value: "VERSION#000001"},
		"createdAt": &types.AttributeValueMemberS{Value: "2026-12-10T10:00:00Z"},
	}
	wrongType := map[string]types.AttributeValue{"sk": &types.AttributeValueMemberN{Value: "1"}}
	tests := []struct {
		name string
		fake *fakeDynamo
	}{
		{"query fails", &fakeDynamo{err: boom}},
		{"bad sort key", &fakeDynamo{items: []map[string]types.AttributeValue{bad}}},
		{"bad createdAt", &fakeDynamo{items: []map[string]types.AttributeValue{badTime}}},
		{"bad updatedAt", &fakeDynamo{items: []map[string]types.AttributeValue{badUpdated}}},
		{"wrong attribute type", &fakeDynamo{items: []map[string]types.AttributeValue{wrongType}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewDatasets(tt.fake, "t").GetLatestDataset(context.Background(), "d"); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestPutDatasetVersionErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"condition failed", &types.ConditionalCheckFailedException{}, dataset.ErrVersionTaken},
		{"other", errors.New("boom"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := NewDatasets(&fakeDynamo{putError: tt.err}, "t").PutDatasetVersion(context.Background(), sample())
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPutThenGetKeepsTheUploadInParts(t *testing.T) {
	fake := &fakeDynamo{}
	repo := NewDatasets(fake, "ceap-dev-state")
	want := sample()
	want.Status = dataset.StatusPendingUpload
	want.Multipart = &dataset.MultipartUpload{ID: "up-1", Key: "uploads/online_retail/12/online_retail.csv", Size: 6 << 30, PartSize: 64 << 20, PartCount: 96}
	if err := repo.PutDatasetVersion(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	fake.items = []map[string]types.AttributeValue{fake.put.Item}
	got, err := repo.GetLatestDataset(context.Background(), "online_retail")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
	}
}
