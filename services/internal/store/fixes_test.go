package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var fixStarted = time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)

func sampleFix() FixAttempt {
	return FixAttempt{
		Program: "data-fix", Subject: "2026-01-10", Attempt: 2, ActionID: "a1", RunID: "r1",
		Job: "ceap-dev-taxi-load", State: FixStarting, StartedAt: fixStarted,
	}
}

func encodeFix(t *testing.T, a FixAttempt) map[string]types.AttributeValue {
	t.Helper()
	av, err := attributevalue.MarshalMap(fixItem{
		PK: FixKey(a.Program, a.Subject), SK: AttemptKey(a.Attempt), Program: a.Program, Subject: a.Subject,
		Attempt: a.Attempt, ActionID: a.ActionID, RunID: a.RunID, Job: a.Job, JobRunID: a.JobRunID,
		State: a.State, StartedAt: FormatStartedAt(a.StartedAt),
	})
	if err != nil {
		t.Fatal(err)
	}
	return av
}

func TestCreateAttemptWritesOnlyWhenAbsent(t *testing.T) {
	f := &fakeDynamo{}
	got, created, err := NewFixes(f, "tbl").CreateAttempt(context.Background(), sampleFix())
	if err != nil || !created || got != sampleFix() {
		t.Fatalf("got %+v, created %v, err %v", got, created, err)
	}
	if aws.ToString(f.put.ConditionExpression) != "attribute_not_exists(pk)" {
		t.Fatalf("condition = %q", aws.ToString(f.put.ConditionExpression))
	}
	if f.put.Item["pk"].(*types.AttributeValueMemberS).Value != "FIX#data-fix#2026-01-10" ||
		f.put.Item["sk"].(*types.AttributeValueMemberS).Value != "ATTEMPT#02" {
		t.Fatalf("key = %v %v", f.put.Item["pk"], f.put.Item["sk"])
	}
}

func TestCreateAttemptReturnsTheExistingItem(t *testing.T) {
	existing := sampleFix()
	existing.JobRunID, existing.State = "jr_1", FixRunning
	f := &fakeDynamo{putError: &types.ConditionalCheckFailedException{}, item: encodeFix(t, existing)}
	got, created, err := NewFixes(f, "tbl").CreateAttempt(context.Background(), sampleFix())
	if err != nil || created || got != existing || !aws.ToBool(f.get.ConsistentRead) {
		t.Fatalf("got %+v, created %v, err %v", got, created, err)
	}
}

func TestLatestAttemptReadsNewestFirst(t *testing.T) {
	f := &fakeDynamo{items: []map[string]types.AttributeValue{encodeFix(t, sampleFix())}}
	got, found, err := NewFixes(f, "tbl").LatestAttempt(context.Background(), "data-fix", "2026-01-10")
	if err != nil || !found || got != sampleFix() || aws.ToBool(f.query.ScanIndexForward) {
		t.Fatalf("got %+v, found %v, err %v", got, found, err)
	}
	f.items = nil
	if _, found, err := NewFixes(f, "tbl").LatestAttempt(context.Background(), "data-fix", "x"); found || err != nil {
		t.Fatalf("found %v, err %v", found, err)
	}
}

func TestMoveAttemptIsConditional(t *testing.T) {
	f := &fakeDynamo{}
	moved, err := NewFixes(f, "tbl").MoveAttempt(context.Background(), sampleFix(), FixStarting, "was")
	if err != nil || !moved || aws.ToString(f.update.ConditionExpression) != "#s = :from AND startedAt = :was" {
		t.Fatalf("moved %v, err %v", moved, err)
	}
	f.updateErr = &types.ConditionalCheckFailedException{}
	if moved, err := NewFixes(f, "tbl").MoveAttempt(context.Background(), sampleFix(), FixStarting, "was"); moved || err != nil {
		t.Fatalf("moved %v, err %v", moved, err)
	}
}

func TestFixErrors(t *testing.T) {
	boom := errors.New("boom")
	ctx, s := context.Background(), NewFixes(&fakeDynamo{err: boom, putError: boom, updateErr: boom}, "tbl")
	if _, _, err := s.CreateAttempt(ctx, sampleFix()); !errors.Is(err, boom) {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := s.GetAttempt(ctx, "p", "s", 1); !errors.Is(err, boom) {
		t.Fatalf("get: %v", err)
	}
	if _, _, err := s.LatestAttempt(ctx, "p", "s"); !errors.Is(err, boom) {
		t.Fatalf("latest: %v", err)
	}
	if _, err := s.MoveAttempt(ctx, sampleFix(), FixStarting, "x"); !errors.Is(err, boom) {
		t.Fatalf("move: %v", err)
	}
	bad := &fakeDynamo{item: map[string]types.AttributeValue{"startedAt": &types.AttributeValueMemberS{Value: "nope"}}}
	if _, _, err := NewFixes(bad, "tbl").GetAttempt(ctx, "p", "s", 1); err == nil {
		t.Fatal("want a decode error")
	}
	if _, found, err := NewFixes(&fakeDynamo{}, "tbl").GetAttempt(ctx, "p", "s", 1); found || err != nil {
		t.Fatalf("found %v, err %v", found, err)
	}
}
