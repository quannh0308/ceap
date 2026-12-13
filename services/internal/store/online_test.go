package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
)

func TestGetFeatureRowReadsNumbers(t *testing.T) {
	fake := &fakeDynamo{item: map[string]types.AttributeValue{"features": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
		"delay_days": &types.AttributeValueMemberN{Value: "8"}, "bad": &types.AttributeValueMemberN{Value: "x"}, "name": &types.AttributeValueMemberS{Value: "a"},
	}}}}
	row, err := NewOnline(fake, "t").GetFeatureRow(context.Background(), "p", "s1")
	if err != nil || !cmp.Equal(row, map[string]float64{"delay_days": 8}) {
		t.Fatalf("row %v, err %v", row, err)
	}
	if got := fake.get.Key["pk"].(*types.AttributeValueMemberS).Value; got != "FEATURES#p" {
		t.Fatalf("pk = %q", got)
	}
}

func TestGetFeatureRowMissingIsNil(t *testing.T) {
	row, err := NewOnline(&fakeDynamo{}, "t").GetFeatureRow(context.Background(), "p", "s1")
	if err != nil || row != nil {
		t.Fatalf("row %v, err %v", row, err)
	}
	if _, err := NewOnline(&fakeDynamo{err: errors.New("down")}, "t").GetFeatureRow(context.Background(), "p", "s"); err == nil {
		t.Fatal("want error")
	}
}

func TestPutOnlineScoreKeysByProgramAndDay(t *testing.T) {
	fake := &fakeDynamo{}
	at := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	err := NewOnline(fake, "t").PutOnlineScore(context.Background(), OnlineScore{Program: "p", Subject: "s1", Score: 0.25, ModelVersion: 7, Shadow: true, At: at})
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.put.Item["pk"].(*types.AttributeValueMemberS).Value; got != "ONLINE#p#2026-12-13" {
		t.Fatalf("pk = %q", got)
	}
	if got := fake.put.Item["score"].(*types.AttributeValueMemberN).Value; got != "0.25" {
		t.Fatalf("score = %q", got)
	}
	fake.putError = errors.New("down")
	if err := NewOnline(fake, "t").PutOnlineScore(context.Background(), OnlineScore{At: at}); err == nil {
		t.Fatal("want error")
	}
}

func TestGetShadowStateDefaultsToShadow(t *testing.T) {
	tests := []struct {
		name string
		item map[string]types.AttributeValue
		want bool
	}{
		{"no item", nil, true},
		{"live", map[string]types.AttributeValue{"live": &types.AttributeValueMemberBOOL{Value: true}}, false},
		{"not live", map[string]types.AttributeValue{"live": &types.AttributeValueMemberBOOL{Value: false}}, true},
	}
	for _, tt := range tests {
		got, err := NewOnline(&fakeDynamo{item: tt.item}, "t").GetShadowState(context.Background(), "p")
		if err != nil || got != tt.want {
			t.Fatalf("%s: shadow %v, err %v", tt.name, got, err)
		}
	}
	if _, err := NewOnline(&fakeDynamo{err: errors.New("down")}, "t").GetShadowState(context.Background(), "p"); err == nil {
		t.Fatal("want error")
	}
}
