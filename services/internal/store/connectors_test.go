package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/app"
)

type deletingDynamo struct {
	*fakeDynamo
	deleted   *dynamodb.DeleteItemInput
	deleteErr error
}

func (d *deletingDynamo) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	d.deleted = in
	return &dynamodb.DeleteItemOutput{}, d.deleteErr
}

var enabledAt = time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)

func sampleLink() app.ConnectorLink {
	return app.ConnectorLink{
		DatasetID: "online_retail", AppID: "csv-url-connector", Name: "daily", Schedule: "rate(1 day)",
		ScheduleName: "ceap-dev-app-csv-url-connector-online_retail",
		Target:       app.Target{Runtime: app.TargetLambda, Name: "ceap-dev-app-csv-url-connector"},
		Config:       map[string]string{"url": "https://data.example.org/a.csv"}, EnabledBy: "sub-1", EnabledAt: enabledAt,
	}
}

func TestConnectorLinkRoundTrips(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{}}
	s := NewConnectors(db, "t")
	ctx := context.Background()
	if err := s.PutConnector(ctx, sampleLink()); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "DATASET#online_retail" || readS(db.put.Item, "sk") != "CONNECTOR#csv-url-connector" {
		t.Fatalf("item %v", db.put.Item)
	}
	stored := db.put.Item
	at := enabledAt.Add(time.Hour)
	stored["lastRunId"], stored["lastStatus"] = &types.AttributeValueMemberS{Value: "run-1"}, &types.AttributeValueMemberS{Value: "failed"}
	stored["lastReason"], stored["lastVersion"] = &types.AttributeValueMemberS{Value: "404"}, &types.AttributeValueMemberN{Value: "3"}
	stored["lastRunAt"] = &types.AttributeValueMemberS{Value: at.Format(time.RFC3339Nano)}
	db.item = stored
	got, err := s.GetConnector(ctx, "online_retail", "csv-url-connector")
	if err != nil {
		t.Fatal(err)
	}
	want := sampleLink()
	want.Last = &app.ConnectorRun{RunID: "run-1", DatasetID: "online_retail", AppID: "csv-url-connector", Version: 3, Status: "failed", Reason: "404", At: at}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("link (-want +got):\n%s", diff)
	}
	db.items = []map[string]types.AttributeValue{stored, s.key("online_retail", connectorLock)}
	list, err := s.ListConnectors(ctx, "online_retail")
	if err != nil || len(list) != 1 || list[0].AppID != "csv-url-connector" {
		t.Fatalf("list %+v err %v", list, err)
	}
	if err := s.DeleteConnector(ctx, "online_retail", "csv-url-connector"); err != nil || readS(db.deleted.Key, "sk") != "CONNECTOR#csv-url-connector" {
		t.Fatalf("delete %v err %v", db.deleted, err)
	}
}

func TestGetConnectorThatIsMissing(t *testing.T) {
	s := NewConnectors(&deletingDynamo{fakeDynamo: &fakeDynamo{}}, "t")
	if _, err := s.GetConnector(context.Background(), "d1", "a1"); !errors.Is(err, app.ErrConnectorNotEnabled) {
		t.Fatalf("err %v", err)
	}
}

func TestConnectorLock(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{}}
	s := NewConnectors(db, "t")
	ctx := context.Background()
	if err := s.TakeConnectorLock(ctx, "online_retail", "run-1", enabledAt); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "sk") != "CONNECTOR#LOCK" || aws.ToString(db.put.ConditionExpression) != "attribute_not_exists(sk) OR expiresAt <= :now" {
		t.Fatalf("put %+v", db.put)
	}
	var expires int64
	if err := attributevalue.Unmarshal(db.put.Item["expiresAt"], &expires); err != nil || expires != enabledAt.Add(time.Hour).Unix() {
		t.Fatalf("expires %d err %v", expires, err)
	}
	db.putError = &types.ConditionalCheckFailedException{}
	if err := s.TakeConnectorLock(ctx, "online_retail", "run-2", enabledAt); !errors.Is(err, app.ErrConnectorBusy) {
		t.Fatalf("err %v", err)
	}
	db.putError = errors.New("down")
	if err := s.TakeConnectorLock(ctx, "online_retail", "run-2", enabledAt); err == nil || errors.Is(err, app.ErrConnectorBusy) {
		t.Fatalf("err %v", err)
	}
	if err := s.ReleaseConnectorLock(ctx, "online_retail", "run-1"); err != nil || aws.ToString(db.deleted.ConditionExpression) != "runId = :run" {
		t.Fatalf("release %+v err %v", db.deleted, err)
	}
	db.deleteErr = &types.ConditionalCheckFailedException{}
	if err := s.ReleaseConnectorLock(ctx, "online_retail", "run-1"); err != nil {
		t.Fatalf("a lock taken over by another run must not fail the release: %v", err)
	}
}

func TestRecordConnectorRun(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{}}
	s := NewConnectors(db, "t")
	run := app.ConnectorRun{RunID: "run-1", DatasetID: "online_retail", AppID: "csv-url-connector", Version: 2, Status: "uploaded", At: enabledAt}
	if err := s.RecordConnectorRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	if readS(db.update.ExpressionAttributeValues, ":status") != "uploaded" || readS(db.update.Key, "sk") != "CONNECTOR#csv-url-connector" {
		t.Fatalf("update %+v", db.update)
	}
	db.updateErr = &types.ConditionalCheckFailedException{}
	if err := s.RecordConnectorRun(context.Background(), run); err != nil {
		t.Fatalf("a disabled connector must not fail the record: %v", err)
	}
	db.updateErr = errors.New("down")
	if err := s.RecordConnectorRun(context.Background(), run); err == nil {
		t.Fatal("want an error")
	}
}

func TestFailPendingVersion(t *testing.T) {
	db := &fakeDynamo{}
	s := NewDatasets(db, "t")
	if err := s.FailPendingVersion(context.Background(), "online_retail", 4, "source returned 404 ", enabledAt); err != nil {
		t.Fatal(err)
	}
	if readS(db.update.ExpressionAttributeValues, ":reason") != "source returned 404" || readS(db.update.Key, "sk") != "VERSION#000004" {
		t.Fatalf("update %+v", db.update)
	}
	db.updateErr = &types.ConditionalCheckFailedException{}
	if err := s.FailPendingVersion(context.Background(), "online_retail", 4, "x", enabledAt); err != nil {
		t.Fatalf("a version the ingest already took must stay as it is: %v", err)
	}
	db.updateErr = errors.New("down")
	if err := s.FailPendingVersion(context.Background(), "online_retail", 4, "x", enabledAt); err == nil {
		t.Fatal("want an error")
	}
}

func TestConnectorStoreErrors(t *testing.T) {
	boom := errors.New("down")
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{err: boom, putError: boom}, deleteErr: boom}
	s := NewConnectors(db, "t")
	ctx := context.Background()
	checks := map[string]error{
		"put":     s.PutConnector(ctx, sampleLink()),
		"delete":  s.DeleteConnector(ctx, "d1", "a1"),
		"release": s.ReleaseConnectorLock(ctx, "d1", "r1"),
	}
	_, checks["get"] = s.GetConnector(ctx, "d1", "a1")
	_, checks["list"] = s.ListConnectors(ctx, "d1")
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}
