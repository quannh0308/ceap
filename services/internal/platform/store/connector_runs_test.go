package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

var runAt = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

func sampleConnectorRun() app.ConnectorRun {
	return app.ConnectorRun{RunID: "r1", AppID: "csv-url-connector", DatasetID: "online_retail", Status: app.RunQueued, At: runAt}
}

func TestPutQueuedRunWritesTheRunItem(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{}}
	if err := NewConnectorRuns(db, "t").PutQueuedRun(context.Background(), sampleConnectorRun()); err != nil {
		t.Fatal(err)
	}
	item := db.put.Item
	if readS(item, "pk") != "CONNECTOR#online_retail" || readS(item, "sk") != "RUN#r1" || readS(item, "gsi1pk") != "CONNECTORRUN#r1" || readS(item, "status") != "queued" {
		t.Fatalf("item %v", item)
	}
}

func TestClaimRunOnlyFromQueued(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"claimed", nil, nil},
		{"already claimed", &types.ConditionalCheckFailedException{}, app.ErrRunClaimed},
		{"dynamo down", errors.New("boom"), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := &deletingDynamo{fakeDynamo: &fakeDynamo{updateErr: tc.err}}
			err := NewConnectorRuns(db, "t").ClaimRun(context.Background(), sampleConnectorRun(), 2, runAt)
			switch {
			case tc.err == nil && err != nil:
				t.Fatal(err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("err %v", err)
			case tc.err != nil && err == nil:
				t.Fatal("no error")
			}
			if aws.ToString(db.update.ConditionExpression) != "attribute_not_exists(pk) OR #s = :queued" {
				t.Fatalf("condition %s", aws.ToString(db.update.ConditionExpression))
			}
		})
	}
}

func TestEndRunIgnoresAFinishedRun(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{updateErr: &types.ConditionalCheckFailedException{}}}
	s := NewConnectorRuns(db, "t")
	run := sampleConnectorRun()
	run.Status, run.Version = app.RunUploaded, 4
	if err := s.FinishRun(context.Background(), run, runAt); err != nil {
		t.Fatal(err)
	}
	checkValuesUsed(t, db.update)
	if err := s.FailRun(context.Background(), run, runAt); err != nil {
		t.Fatal(err)
	}
	checkValuesUsed(t, db.update)
	if err := s.ClaimRun(context.Background(), run, 1, runAt); err == nil {
		t.Fatal("want claimed")
	}
	checkValuesUsed(t, db.update)
	db.updateErr = errors.New("boom")
	if err := s.FinishRun(context.Background(), run, runAt); err == nil {
		t.Fatal("want error")
	}
}

func checkValuesUsed(t *testing.T, in *dynamodb.UpdateItemInput) {
	t.Helper()
	expr := aws.ToString(in.UpdateExpression) + " " + aws.ToString(in.ConditionExpression)
	for k := range in.ExpressionAttributeValues {
		if !strings.Contains(expr, k) {
			t.Fatalf("value %s is not used in %q", k, expr)
		}
	}
}

func TestGetRunReadsTheIndex(t *testing.T) {
	db := &deletingDynamo{fakeDynamo: &fakeDynamo{}}
	s := NewConnectorRuns(db, "t")
	if _, err := s.GetRun(context.Background(), "r1"); !errors.Is(err, app.ErrRunNotFound) {
		t.Fatalf("err %v", err)
	}
	if err := s.PutQueuedRun(context.Background(), sampleConnectorRun()); err != nil {
		t.Fatal(err)
	}
	db.items = []map[string]types.AttributeValue{db.put.Item}
	got, err := s.GetRun(context.Background(), "r1")
	if err != nil || got.Status != app.RunQueued || got.DatasetID != "online_retail" || !got.At.Equal(runAt) {
		t.Fatalf("got %+v err %v", got, err)
	}
	if aws.ToString(db.query.IndexName) != RunIndex {
		t.Fatalf("index %s", aws.ToString(db.query.IndexName))
	}
	db.err = errors.New("boom")
	if _, err := s.GetRun(context.Background(), "r1"); err == nil {
		t.Fatal("want error")
	}
}
