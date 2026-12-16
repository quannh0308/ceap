package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

func TestSourcesRoundTripASourceAndItsCheck(t *testing.T) {
	f := &fakeDynamo{}
	s := NewSources(f, "t")
	src := source.Source{ID: "noaa", Kind: source.KindS3, Target: source.TargetIngest, Bucket: "noaa-ghcn-pds", Access: source.AccessOpen, CreatedAt: created, Check: &source.Check{OK: true}}
	if err := s.PutSource(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(f.put.ConditionExpression) != "attribute_not_exists(pk)" || f.put.Item["pk"].(*types.AttributeValueMemberS).Value != "SOURCE#noaa" {
		t.Fatalf("put %+v", f.put)
	}
	if _, ok := f.put.Item["check"]; ok {
		t.Fatal("a new source has no check yet")
	}
	f.item = f.put.Item
	f.item["check"] = &types.AttributeValueMemberS{Value: `{"ok":false,"checkedAt":"2026-12-10T10:00:00Z","problems":["no object"]}`}
	got, err := s.GetSource(context.Background(), "noaa")
	if err != nil || got.Bucket != "noaa-ghcn-pds" || got.Check == nil || got.Check.Problems[0] != "no object" || !got.CreatedAt.Equal(created) {
		t.Fatalf("got %+v %v", got, err)
	}
	if err := s.PutCheck(context.Background(), "noaa", source.Check{OK: true}); err != nil || !strings.Contains(f.update.ExpressionAttributeValues[":c"].(*types.AttributeValueMemberS).Value, `"ok":true`) {
		t.Fatalf("check %v", err)
	}
}

func TestSourcesErrors(t *testing.T) {
	f := &fakeDynamo{putError: &types.ConditionalCheckFailedException{}}
	s := NewSources(f, "t")
	if err := s.PutSource(context.Background(), source.Source{ID: "noaa"}); !errors.Is(err, source.ErrTaken) || !errors.Is(err, dataset.ErrVersionTaken) {
		t.Fatalf("taken %v", err)
	}
	f.putError = errors.New("boom")
	if err := s.PutSource(context.Background(), source.Source{ID: "noaa"}); err == nil || errors.Is(err, source.ErrTaken) {
		t.Fatalf("put %v", err)
	}
	if _, err := s.GetSource(context.Background(), "ghost"); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("missing %v", err)
	}
	f.item = map[string]types.AttributeValue{"source": &types.AttributeValueMemberS{Value: "{"}}
	if _, err := s.GetSource(context.Background(), "bad"); err == nil {
		t.Fatal("want decode error")
	}
	f.item = map[string]types.AttributeValue{"source": &types.AttributeValueMemberS{Value: "{}"}, "check": &types.AttributeValueMemberS{Value: "{"}}
	if _, err := s.GetSource(context.Background(), "bad"); err == nil {
		t.Fatal("want check decode error")
	}
	f.err = errors.New("boom")
	if _, err := s.GetSource(context.Background(), "x"); err == nil {
		t.Fatal("want get error")
	}
	f.updateErr = errors.New("boom")
	if err := s.PutCheck(context.Background(), "x", source.Check{}); err == nil {
		t.Fatal("want update error")
	}
}

func TestImportsRoundTripAndStartOnlyWithTheSeenEstimate(t *testing.T) {
	f := &fakeDynamo{}
	s := NewSources(f, "t")
	if err := s.PutImport(context.Background(), source.Import{Dataset: "weather", Version: 2, Source: "noaa", CreatedAt: created}); err != nil {
		t.Fatal(err)
	}
	if f.put.Item["sk"].(*types.AttributeValueMemberS).Value != "IMPORT#000002" {
		t.Fatalf("put %+v", f.put.Item)
	}
	f.item = f.put.Item
	f.item["estimate"] = &types.AttributeValueMemberS{Value: `{"id":"e1","objects":3,"bytes":10,"usd":0.01,"inputs":["3 objects"]}`}
	got, err := s.GetImport(context.Background(), "weather", 2)
	if err != nil || got.Estimate == nil || got.Estimate.ID != "e1" || got.Source != "noaa" {
		t.Fatalf("got %+v %v", got, err)
	}
	if err := s.MarkImportStarted(context.Background(), "weather", 2, "u1", "e1"); err != nil || f.update.ExpressionAttributeValues[":e"].(*types.AttributeValueMemberS).Value != `"id":"e1"` {
		t.Fatalf("start %v", err)
	}
	f.updateErr = &types.ConditionalCheckFailedException{}
	var field *source.FieldError
	if err := s.MarkImportStarted(context.Background(), "weather", 2, "u1", "e0"); !errors.As(err, &field) || field.Field != "estimateId" {
		t.Fatalf("stale %v", err)
	}
	f.updateErr = errors.New("boom")
	if err := s.MarkImportStarted(context.Background(), "weather", 2, "u1", "e1"); err == nil || errors.As(err, &field) {
		t.Fatalf("other %v", err)
	}
}

func TestImportErrors(t *testing.T) {
	f := &fakeDynamo{putError: errors.New("boom")}
	s := NewSources(f, "t")
	if err := s.PutImport(context.Background(), source.Import{}); err == nil {
		t.Fatal("want put error")
	}
	if _, err := s.GetImport(context.Background(), "w", 1); !errors.Is(err, dataset.ErrNotFound) {
		t.Fatalf("missing %v", err)
	}
	f.item = map[string]types.AttributeValue{"estimate": &types.AttributeValueMemberS{Value: "{"}}
	if _, err := s.GetImport(context.Background(), "w", 1); err == nil {
		t.Fatal("want decode error")
	}
	f.item = map[string]types.AttributeValue{"createdAt": &types.AttributeValueMemberS{Value: "not a time"}}
	if _, err := s.GetImport(context.Background(), "w", 1); err == nil {
		t.Fatal("want item decode error")
	}
	f.err = errors.New("boom")
	if _, err := s.GetImport(context.Background(), "w", 1); err == nil {
		t.Fatal("want get error")
	}
}
