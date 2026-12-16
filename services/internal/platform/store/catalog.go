package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	DatasetCatalogKey = "CATALOG#DATASET"
	ProgramCatalogKey = "CATALOG#PROGRAM"
	ListPageSize      = 20
	CatalogListSize   = 500
	catalogScanLimit  = 5000
)

type Catalog struct {
	client DynamoAPI
	table  string
}

func NewCatalog(client DynamoAPI, table string) *Catalog {
	return &Catalog{client: client, table: table}
}

func catalogSortKey(id string, version int) string { return id + "#" + VersionKey(version) }

func (c *Catalog) queryLatestItems(ctx context.Context, partition string) ([]map[string]types.AttributeValue, error) {
	var latest []map[string]types.AttributeValue
	seen := map[string]bool{}
	var start map[string]types.AttributeValue
	for scanned := 0; scanned < catalogScanLimit && len(latest) < CatalogListSize; {
		out, err := c.client.Query(ctx, &dynamodb.QueryInput{
			TableName: aws.String(c.table), IndexName: aws.String(RunIndex),
			KeyConditionExpression:    aws.String("gsi1pk = :pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: partition}},
			ScanIndexForward:          aws.Bool(false), ExclusiveStartKey: start,
		})
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", partition, err)
		}
		latest = appendLatest(latest, seen, out.Items)
		scanned += len(out.Items)
		if start = out.LastEvaluatedKey; start == nil {
			break
		}
	}
	return latest, nil
}

func appendLatest(latest []map[string]types.AttributeValue, seen map[string]bool, items []map[string]types.AttributeValue) []map[string]types.AttributeValue {
	for _, item := range items {
		id := readCatalogID(item)
		if seen[id] || len(latest) >= CatalogListSize {
			continue
		}
		seen[id] = true
		latest = append(latest, item)
	}
	return latest
}

func readCatalogID(item map[string]types.AttributeValue) string {
	sk, _ := item["gsi1sk"].(*types.AttributeValueMemberS)
	if sk == nil {
		return ""
	}
	id, _, _ := strings.Cut(sk.Value, "#VERSION#")
	return id
}

// ListDatasets reads the latest version of each dataset and keeps the ones in reach.
func (c *Catalog) ListDatasets(ctx context.Context, reach access.Reach) ([]dataset.Dataset, error) {
	items, err := c.queryLatestItems(ctx, DatasetCatalogKey)
	if err != nil {
		return nil, err
	}
	out := make([]dataset.Dataset, 0, len(items))
	for _, raw := range items {
		var item datasetItem
		if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
			return nil, fmt.Errorf("decode dataset: %w", err)
		}
		d, err := convertItem(strings.TrimPrefix(item.PK, "DATASET#"), item)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return access.Keep(ctx, reach, "catalog_datasets", org.Read, out, func(d *dataset.Dataset) access.Object {
		return access.Object{Kind: "dataset", ID: d.ID}
	})
}

// ListPrograms reads the latest version of each program and keeps the ones in reach.
func (c *Catalog) ListPrograms(ctx context.Context, reach access.Reach) ([]program.Version, error) {
	items, err := c.queryLatestItems(ctx, ProgramCatalogKey)
	if err != nil {
		return nil, err
	}
	out := make([]program.Version, 0, len(items))
	for _, raw := range items {
		v, err := convertProgramItem(readCatalogID(raw), raw)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return access.Keep(ctx, reach, "catalog_programs", org.Read, out, func(v *program.Version) access.Object {
		return access.Object{Kind: "program", ID: v.ID}
	})
}

func (c *Catalog) ListProgramRuns(ctx context.Context, programID string, limit int) ([]Run, error) {
	out, err := c.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(c.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :run)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk":  &types.AttributeValueMemberS{Value: ProgramKey(programID)},
			":run": &types.AttributeValueMemberS{Value: "RUN#"},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(int32(min(max(limit, 1), ListPageSize))),
	})
	if err != nil {
		return nil, fmt.Errorf("query runs of %s: %w", programID, err)
	}
	runs := make([]Run, 0, len(out.Items))
	for _, raw := range out.Items {
		r, err := convertRunItem(raw)
		if err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, nil
}
