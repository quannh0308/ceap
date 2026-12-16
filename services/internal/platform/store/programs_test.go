package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

var errBoom = errors.New("boom")

func sampleProgram() program.Version {
	b := program.Bundle{SpecYAML: "program: catalog-fill\n", GapsSQL: "SELECT 1 FROM {{dataset}}"}
	return program.Version{
		ID: "catalog-fill", Version: 3, Hash: program.HashBundle(b), SpecYAML: b.SpecYAML, GapsSQL: b.GapsSQL,
		DatasetID: "online_retail", CreatedBy: "user-sub", CreatedAt: created,
	}
}

func TestPutProgramThenFetchRoundTrips(t *testing.T) {
	fake := &fakeDynamo{}
	repo := NewPrograms(fake, "ceap-dev-state")
	if err := repo.PutProgramVersion(context.Background(), sampleProgram()); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.put.ConditionExpression) != "attribute_not_exists(sk)" {
		t.Fatalf("condition = %q", aws.ToString(fake.put.ConditionExpression))
	}
	keys := [2]string{fake.put.Item["pk"].(*types.AttributeValueMemberS).Value, fake.put.Item["sk"].(*types.AttributeValueMemberS).Value}
	if keys != [2]string{"PROGRAM#catalog-fill", "VERSION#000003"} {
		t.Fatalf("keys = %v", keys)
	}
	fake.items, fake.item = []map[string]types.AttributeValue{fake.put.Item}, fake.put.Item
	latest, err := repo.GetLatestProgram(context.Background(), "catalog-fill")
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToBool(fake.query.ScanIndexForward) || aws.ToInt32(fake.query.Limit) != 1 {
		t.Fatalf("query = %+v", fake.query)
	}
	byVersion, err := repo.GetProgramVersion(context.Background(), "catalog-fill", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []program.Version{latest, byVersion} {
		if diff := cmp.Diff(sampleProgram(), got); diff != "" {
			t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
		}
	}
}

func TestProgramStoreErrors(t *testing.T) {
	ctx := context.Background()
	conflict := NewPrograms(&fakeDynamo{putError: &types.ConditionalCheckFailedException{}}, "t")
	if err := conflict.PutProgramVersion(ctx, sampleProgram()); !errors.Is(err, program.ErrVersionConflict) {
		t.Fatalf("conflict err = %v", err)
	}
	down := NewPrograms(&fakeDynamo{putError: errBoom, err: errBoom}, "t")
	if err := down.PutProgramVersion(ctx, sampleProgram()); !errors.Is(err, errBoom) {
		t.Fatalf("put err = %v", err)
	}
	if _, err := down.GetLatestProgram(ctx, "x"); !errors.Is(err, errBoom) {
		t.Fatalf("query err = %v", err)
	}
	if _, err := down.GetProgramVersion(ctx, "x", 1); !errors.Is(err, errBoom) {
		t.Fatalf("get err = %v", err)
	}
	empty := NewPrograms(&fakeDynamo{}, "t")
	if _, err := empty.GetLatestProgram(ctx, "x"); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("missing program err = %v", err)
	}
	if _, err := empty.GetProgramVersion(ctx, "x", 9); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("missing version err = %v", err)
	}
}

func TestProgramItemDecodeErrors(t *testing.T) {
	item := func(sk, at string) map[string]types.AttributeValue {
		return map[string]types.AttributeValue{
			"sk":        &types.AttributeValueMemberS{Value: sk},
			"createdAt": &types.AttributeValueMemberS{Value: at},
		}
	}
	for _, raw := range []map[string]types.AttributeValue{
		item("VERSION#x", "2026-12-10T10:00:00Z"),
		item("VERSION#000001", "yesterday"),
		{"sk": &types.AttributeValueMemberN{Value: "1"}},
	} {
		repo := NewPrograms(&fakeDynamo{item: raw}, "t")
		if _, err := repo.GetProgramVersion(context.Background(), "x", 1); err == nil {
			t.Fatalf("no error for %v", raw)
		}
	}
}

func TestHashSurvivesStoreAndFetch(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b := program.Bundle{SpecYAML: rapid.String().Draw(t, "spec"), GapsSQL: rapid.String().Draw(t, "sql")}
		v := sampleProgram()
		v.SpecYAML, v.GapsSQL, v.Hash = b.SpecYAML, b.GapsSQL, program.HashBundle(b)
		fake := &fakeDynamo{}
		repo := NewPrograms(fake, "t")
		if err := repo.PutProgramVersion(context.Background(), v); err != nil {
			t.Fatal(err)
		}
		fake.item = fake.put.Item
		got, err := repo.GetProgramVersion(context.Background(), v.ID, v.Version)
		if err != nil {
			t.Fatal(err)
		}
		fetched := program.HashBundle(program.Bundle{SpecYAML: got.SpecYAML, GapsSQL: got.GapsSQL})
		if fetched != v.Hash || got.Hash != v.Hash {
			t.Fatalf("hash %s, stored %s, fetched %s", v.Hash, got.Hash, fetched)
		}
	})
}
