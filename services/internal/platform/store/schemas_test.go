package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

func confirmedSchema() dataset.Schema {
	return dataset.Schema{
		Status: dataset.SchemaConfirmed, Source: dataset.SourceLLM, EntityKey: []string{"stock_code"},
		TimeColumn: "invoice_date", PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"price": "unit price"},
		Personal: []personal.Finding{{Column: "phone__h", Kind: "phone", Reason: "the column name says phone", Normaliser: "phone@1"}},
		Reasons:  []string{"stock_code repeats"}, ConfirmedBy: "user-1", ConfirmedAt: created,
		Summary: "Sales lines.", About: []string{"Each row is one product line."}, GoodFor: []string{"Filling descriptions"}, RowNoun: "product line",
	}
}

func applyUpdate(t *testing.T, fake *fakeDynamo) map[string]types.AttributeValue {
	t.Helper()
	item := fake.put.Item
	values := fake.update.ExpressionAttributeValues
	item["schemaStatus"], item["schema"] = values[":ss"], values[":sc"]
	if by, ok := values[":by"]; ok {
		item["confirmedBy"], item["confirmedAt"] = by, values[":at"]
	}
	return item
}

func TestPutSchemaThenGetVersionRoundTrips(t *testing.T) {
	fake := &fakeDynamo{}
	repo := NewDatasets(fake, "ceap-dev-state")
	if err := repo.PutDatasetVersion(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	if err := repo.PutSchema(context.Background(), "online_retail", 12, confirmedSchema()); err != nil {
		t.Fatal(err)
	}
	u := fake.update
	if aws.ToString(u.ConditionExpression) != "#s = :ready" || strings.Contains(aws.ToString(u.UpdateExpression), "REMOVE") {
		t.Fatalf("update = %+v", u)
	}
	fake.item = applyUpdate(t, fake)
	got, err := repo.GetDatasetVersion(context.Background(), "online_retail", 12)
	if err != nil {
		t.Fatal(err)
	}
	want := sample()
	want.Schema = confirmedSchema()
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("round trip (-want +got):\n%s", diff)
	}
	if sk := fake.get.Key["sk"].(*types.AttributeValueMemberS).Value; sk != "VERSION#000012" || !aws.ToBool(fake.get.ConsistentRead) {
		t.Fatalf("get = %+v", fake.get)
	}
}

func TestPutSchemaClearsTheConfirmationOfAProposal(t *testing.T) {
	fake := &fakeDynamo{}
	err := NewDatasets(fake, "t").PutSchema(context.Background(), "d", 1, dataset.Schema{Status: dataset.SchemaProposed, Source: dataset.SourceRules})
	if err != nil {
		t.Fatal(err)
	}
	if got := aws.ToString(fake.update.UpdateExpression); got != "SET schemaStatus = :ss, #schema = :sc REMOVE confirmedBy, confirmedAt" {
		t.Fatalf("update = %s", got)
	}
}

func TestPutSchemaErrors(t *testing.T) {
	failed := &types.ConditionalCheckFailedException{Item: map[string]types.AttributeValue{"status": &types.AttributeValueMemberS{Value: "PROFILING"}}}
	err := NewDatasets(&fakeDynamo{updateErr: failed}, "t").PutSchema(context.Background(), "d", 3, confirmedSchema())
	var state *dataset.StatusError
	if !errors.As(err, &state) || state.Status != dataset.StatusProfiling || state.Version != 3 || !errors.Is(err, dataset.ErrNotReady) {
		t.Fatalf("err = %v", err)
	}
	err = NewDatasets(&fakeDynamo{updateErr: &types.ConditionalCheckFailedException{}}, "t").PutSchema(context.Background(), "d", 3, confirmedSchema())
	if !errors.As(err, &state) || state.Status != "" {
		t.Fatalf("err = %v", err)
	}
	if err := NewDatasets(&fakeDynamo{updateErr: errors.New("boom")}, "t").PutSchema(context.Background(), "d", 3, confirmedSchema()); err == nil {
		t.Fatal("want an error")
	}
}

func TestGetDatasetVersionErrors(t *testing.T) {
	sk := &types.AttributeValueMemberS{Value: "VERSION#000001"}
	at := &types.AttributeValueMemberS{Value: "2026-12-10T10:00:00Z"}
	tests := []struct {
		name string
		fake *fakeDynamo
		want error
	}{
		{"missing", &fakeDynamo{}, dataset.ErrNotFound},
		{"get fails", &fakeDynamo{err: errors.New("boom")}, nil},
		{"wrong type", &fakeDynamo{item: map[string]types.AttributeValue{"sk": &types.AttributeValueMemberN{Value: "1"}}}, nil},
		{"bad confirmedAt", &fakeDynamo{item: map[string]types.AttributeValue{
			"sk": sk, "createdAt": at, "updatedAt": at, "confirmedAt": &types.AttributeValueMemberS{Value: "x"},
		}}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewDatasets(tt.fake, "t").GetDatasetVersion(context.Background(), "d", 1)
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
