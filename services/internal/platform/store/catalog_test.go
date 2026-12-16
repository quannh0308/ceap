package store

import (
	"context"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type catalogDynamo struct {
	fakeDynamo
	pages   [][]map[string]types.AttributeValue
	queries []*dynamodb.QueryInput
}

func (f *catalogDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.queries = append(f.queries, in)
	if f.err != nil {
		return nil, f.err
	}
	page := f.pages[len(f.queries)-1]
	out := &dynamodb.QueryOutput{Items: page}
	if len(f.queries) < len(f.pages) {
		out.LastEvaluatedKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "next"}}
	}
	return out, nil
}

func putDatasetItem(t *testing.T, id string, version int) map[string]types.AttributeValue {
	t.Helper()
	fake := &fakeDynamo{}
	d := sample()
	d.ID, d.Version = id, version
	if err := NewDatasets(fake, "t").PutDatasetVersion(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	return fake.put.Item
}

func TestPutDatasetWritesTheCatalogIndexKeys(t *testing.T) {
	item := putDatasetItem(t, "orders", 3)
	if got := item["gsi1pk"].(*types.AttributeValueMemberS).Value; got != DatasetCatalogKey {
		t.Fatalf("gsi1pk = %q", got)
	}
	if got := item["gsi1sk"].(*types.AttributeValueMemberS).Value; got != "orders#VERSION#000003" {
		t.Fatalf("gsi1sk = %q", got)
	}
}

func TestListDatasetsKeepsTheNewestVersionOfEachAcrossPages(t *testing.T) {
	fake := &catalogDynamo{pages: [][]map[string]types.AttributeValue{
		{putDatasetItem(t, "orders", 2), putDatasetItem(t, "orders", 1)},
		{putDatasetItem(t, "catalog", 5)},
	}}
	got, err := NewCatalog(fake, "t").ListDatasets(context.Background(), access.SystemReach)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "orders" || got[0].Version != 2 || got[1].ID != "catalog" {
		t.Fatalf("datasets = %+v", got)
	}
	if len(fake.queries) != 2 || aws.ToString(fake.queries[0].IndexName) != RunIndex || aws.ToBool(fake.queries[0].ScanIndexForward) {
		t.Fatalf("queries = %+v", fake.queries)
	}
}

func TestListDatasetsReturnsMoreThanOnePageOfDatasets(t *testing.T) {
	var page []map[string]types.AttributeValue
	for i := range ListPageSize + 25 {
		page = append(page, putDatasetItem(t, fmt.Sprintf("ds%03d", i), 1))
	}
	got, err := NewCatalog(&catalogDynamo{pages: [][]map[string]types.AttributeValue{page}}, "t").ListDatasets(context.Background(), access.SystemReach)
	if err != nil || len(got) != ListPageSize+25 {
		t.Fatalf("len = %d, err = %v", len(got), err)
	}
}

func TestListDatasetsStopsAtTheCatalogSize(t *testing.T) {
	var page []map[string]types.AttributeValue
	for i := range CatalogListSize + 5 {
		page = append(page, putDatasetItem(t, fmt.Sprintf("ds%04d", i), 1))
	}
	got, err := NewCatalog(&catalogDynamo{pages: [][]map[string]types.AttributeValue{page}}, "t").ListDatasets(context.Background(), access.SystemReach)
	if err != nil || len(got) != CatalogListSize {
		t.Fatalf("len = %d, err = %v", len(got), err)
	}
}

func TestListProgramsReadsTheCatalog(t *testing.T) {
	fake := &fakeDynamo{}
	if err := NewPrograms(fake, "t").PutProgramVersion(context.Background(), sampleProgram()); err != nil {
		t.Fatal(err)
	}
	got, err := NewCatalog(&catalogDynamo{pages: [][]map[string]types.AttributeValue{{fake.put.Item}}}, "t").ListPrograms(context.Background(), access.SystemReach)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != sampleProgram().ID || got[0].Version != sampleProgram().Version {
		t.Fatalf("programs = %+v", got)
	}
}

func TestListProgramRunsQueriesNewestFirstWithTheLimit(t *testing.T) {
	item, err := marshalRunForTest(sampleRun())
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeDynamo{items: []map[string]types.AttributeValue{item}}
	got, err := NewCatalog(fake, "t").ListProgramRuns(context.Background(), "review-request", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RunID != sampleRun().RunID {
		t.Fatalf("runs = %+v", got)
	}
	if aws.ToInt32(fake.query.Limit) != ListPageSize || aws.ToBool(fake.query.ScanIndexForward) {
		t.Fatalf("query = %+v", fake.query)
	}
}

func TestCatalogErrors(t *testing.T) {
	ctx := context.Background()
	catalog := NewCatalog(&catalogDynamo{fakeDynamo: fakeDynamo{err: errBoom}}, "t")
	if _, err := catalog.ListDatasets(ctx, access.SystemReach); !errors.Is(err, errBoom) {
		t.Fatalf("datasets err = %v", err)
	}
	if _, err := catalog.ListPrograms(ctx, access.SystemReach); !errors.Is(err, errBoom) {
		t.Fatalf("programs err = %v", err)
	}
	if _, err := NewCatalog(&fakeDynamo{err: errBoom}, "t").ListProgramRuns(ctx, "p", 1); !errors.Is(err, errBoom) {
		t.Fatalf("runs err = %v", err)
	}
	bad := map[string]types.AttributeValue{"gsi1sk": &types.AttributeValueMemberS{Value: "x#VERSION#1"}, "sk": &types.AttributeValueMemberS{Value: "bad"}}
	broken := NewCatalog(&catalogDynamo{pages: [][]map[string]types.AttributeValue{{bad}}}, "t")
	if _, err := broken.ListDatasets(ctx, access.SystemReach); err == nil {
		t.Fatal("want a decode error for datasets")
	}
	broken = NewCatalog(&catalogDynamo{pages: [][]map[string]types.AttributeValue{{bad}}}, "t")
	if _, err := broken.ListPrograms(ctx, access.SystemReach); err == nil {
		t.Fatal("want a decode error for programs")
	}
	if _, err := NewCatalog(&fakeDynamo{items: []map[string]types.AttributeValue{bad}}, "t").ListProgramRuns(ctx, "p", 1); err == nil {
		t.Fatal("want a decode error for runs")
	}
}

func TestReadCatalogIDWithoutTheKey(t *testing.T) {
	if got := readCatalogID(map[string]types.AttributeValue{}); got != "" {
		t.Fatalf("id = %q", got)
	}
}

func marshalRunForTest(r Run) (map[string]types.AttributeValue, error) {
	return attributevalue.MarshalMap(buildRunItem(r))
}
