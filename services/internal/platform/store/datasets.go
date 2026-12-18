package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type DynamoAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

type Datasets struct {
	client DynamoAPI
	table  string
}

type datasetItem struct {
	PK          string              `dynamodbav:"pk"`
	SK          string              `dynamodbav:"sk"`
	GSI1PK      string              `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK      string              `dynamodbav:"gsi1sk,omitempty"`
	Status      string              `dynamodbav:"status"`
	Kind        string              `dynamodbav:"kind,omitempty"`
	Runs        int                 `dynamodbav:"runs,omitempty"`
	RunRows     int64               `dynamodbav:"runRows,omitempty"`
	Reason      string              `dynamodbav:"reason,omitempty"`
	Skipped     string              `dynamodbav:"checksSkipped,omitempty"`
	Steps       []dataset.Skip      `dynamodbav:"skipped,omitempty"`
	Costs       map[string]costItem `dynamodbav:"costs,omitempty"`
	RunCount    map[string]int      `dynamodbav:"runcount,omitempty"`
	Expected    *expectedItem       `dynamodbav:"expected,omitempty"`
	FlowStarted string              `dynamodbav:"flowStartedAt,omitempty"`
	Execution   string              `dynamodbav:"ingestExecution,omitempty"`
	Refusal     *refusalItem        `dynamodbav:"refusal,omitempty"`
	Upload      *uploadItem         `dynamodbav:"upload,omitempty"`
	Format      string              `dynamodbav:"format"`
	FileName    string              `dynamodbav:"fileName"`
	Table       string              `dynamodbav:"table"`
	RowCount    int64               `dynamodbav:"rowCount,omitempty"`
	ColumnCount int                 `dynamodbav:"columnCount,omitempty"`
	CreatedAt   string              `dynamodbav:"createdAt"`
	UpdatedAt   string              `dynamodbav:"updatedAt"`

	SchemaStatus string      `dynamodbav:"schemaStatus,omitempty"`
	Schema       *schemaItem `dynamodbav:"schema,omitempty"`
	ConfirmedBy  string      `dynamodbav:"confirmedBy,omitempty"`
	ConfirmedAt  string      `dynamodbav:"confirmedAt,omitempty"`
}

type schemaItem struct {
	Source       string            `dynamodbav:"source,omitempty"`
	EntityKey    []string          `dynamodbav:"entityKey,omitempty"`
	TimeColumn   string            `dynamodbav:"timeColumn,omitempty"`
	PIIColumns   []string          `dynamodbav:"piiColumns,omitempty"`
	Personal     []personalItem    `dynamodbav:"personal,omitempty"`
	Meanings     map[string]string `dynamodbav:"meanings,omitempty"`
	Reasons      []string          `dynamodbav:"reasons,omitempty"`
	Summary      string            `dynamodbav:"summary,omitempty"`
	About        []string          `dynamodbav:"about,omitempty"`
	GoodFor      []string          `dynamodbav:"goodFor,omitempty"`
	RowNoun      string            `dynamodbav:"rowNoun,omitempty"`
	SuggestedKey []string          `dynamodbav:"suggestedKey,omitempty"`
}

func NewDatasets(client DynamoAPI, table string) *Datasets {
	return &Datasets{client: client, table: table}
}

func DatasetKey(id string) string { return "DATASET#" + id }

func VersionKey(version int) string { return fmt.Sprintf("VERSION#%06d", version) }

func (s *Datasets) GetLatestDataset(ctx context.Context, id string) (dataset.Dataset, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :version)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk":      &types.AttributeValueMemberS{Value: DatasetKey(id)},
			":version": &types.AttributeValueMemberS{Value: "VERSION#"},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(1),
		ConsistentRead:   aws.Bool(true),
	})
	if err != nil {
		return dataset.Dataset{}, fmt.Errorf("query dataset %s: %w", id, err)
	}
	if len(out.Items) == 0 {
		return dataset.Dataset{}, fmt.Errorf("dataset %s: %w", id, dataset.ErrNotFound)
	}
	var item datasetItem
	if err := attributevalue.UnmarshalMap(out.Items[0], &item); err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s: %w", id, err)
	}
	return convertItem(id, item)
}

func (s *Datasets) PutDatasetVersion(ctx context.Context, d dataset.Dataset) error {
	av, err := attributevalue.MarshalMap(datasetItem{
		PK: DatasetKey(d.ID), SK: VersionKey(d.Version), GSI1PK: DatasetCatalogKey, GSI1SK: catalogSortKey(d.ID, d.Version),
		Status: string(d.Status), Reason: d.Reason, Kind: string(d.Kind),
		Format: string(d.Format), FileName: d.FileName, Table: d.Table, RowCount: d.RowCount,
		ColumnCount: d.ColumnCount, CreatedAt: d.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: d.UpdatedAt.UTC().Format(time.RFC3339), Upload: convertUpload(d.Multipart),
	})
	if err != nil {
		return fmt.Errorf("encode dataset %s: %w", d.ID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		Item:                av,
		ConditionExpression: aws.String("attribute_not_exists(pk)"),
	})
	var conflict *types.ConditionalCheckFailedException
	if errors.As(err, &conflict) {
		return fmt.Errorf("put dataset %s version %d: %w", d.ID, d.Version, dataset.ErrVersionTaken)
	}
	if err != nil {
		return fmt.Errorf("put dataset %s version %d: %w", d.ID, d.Version, err)
	}
	return nil
}

func convertItem(id string, item datasetItem) (dataset.Dataset, error) {
	var version int
	if _, err := fmt.Sscanf(item.SK, "VERSION#%d", &version); err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s sort key %q: %w", id, item.SK, err)
	}
	created, err := time.Parse(time.RFC3339, item.CreatedAt)
	if err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s createdAt: %w", id, err)
	}
	updated, err := time.Parse(time.RFC3339, item.UpdatedAt)
	if err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s updatedAt: %w", id, err)
	}
	schema, err := convertSchema(item)
	if err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s: %w", id, err)
	}
	return dataset.Dataset{
		ID: id, Version: version, Kind: dataset.Kind(item.Kind), Runs: item.Runs, RunRows: item.RunRows, Format: dataset.Format(item.Format), FileName: item.FileName,
		Status: dataset.Status(item.Status), Table: item.Table, RowCount: item.RowCount,
		ColumnCount: item.ColumnCount, Reason: item.Reason, ChecksSkipped: item.Skipped, Skipped: item.Steps, CreatedAt: created, UpdatedAt: updated, Schema: schema,
		Costs: convertCosts(item.Costs, item.RunCount), Refusal: convertRefusal(item.Refusal), Multipart: item.Upload.convert(),
		Expected: item.Expected.convert(), FlowStartedAt: parseStamp(item.FlowStarted), Execution: item.Execution,
	}, nil
}

func (s *Datasets) ListDatasetVersions(ctx context.Context, id string) ([]dataset.Dataset, error) {
	in := &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :version)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk":      &types.AttributeValueMemberS{Value: DatasetKey(id)},
			":version": &types.AttributeValueMemberS{Value: "VERSION#"},
		},
		ScanIndexForward: aws.Bool(false),
		ConsistentRead:   aws.Bool(true),
	}
	var out []dataset.Dataset
	for {
		page, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list dataset %s versions: %w", id, err)
		}
		for _, raw := range page.Items {
			var item datasetItem
			if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
				return nil, fmt.Errorf("decode dataset %s: %w", id, err)
			}
			d, err := convertItem(id, item)
			if err != nil {
				return nil, err
			}
			out = append(out, d)
		}
		if len(page.LastEvaluatedKey) == 0 {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

type costItem struct {
	Estimate   float64  `dynamodbav:"estimateUsd"`
	Actual     *float64 `dynamodbav:"actualUsd,omitempty"`
	DPUSeconds float64  `dynamodbav:"dpuSeconds,omitempty"`
	ReservedAt string   `dynamodbav:"reservedAt,omitempty"`
	StartedAt  string   `dynamodbav:"startedAt,omitempty"`
	EndedAt    string   `dynamodbav:"endedAt,omitempty"`
	RunSeconds int      `dynamodbav:"runSeconds,omitempty"`
	Attempt    int      `dynamodbav:"attempt,omitempty"`
}

type expectedItem struct {
	Rows           int64   `dynamodbav:"rows"`
	IngestMinutes  float64 `dynamodbav:"ingestMinutes"`
	ProfileMinutes float64 `dynamodbav:"profileMinutes"`
	IngestTimeout  int     `dynamodbav:"ingestTimeoutMinutes"`
	ProfileTimeout int     `dynamodbav:"profileTimeoutMinutes"`
}

func (e *expectedItem) convert() *dataset.Expected {
	if e == nil {
		return nil
	}
	return &dataset.Expected{Rows: e.Rows, IngestMinutes: e.IngestMinutes, ProfileMinutes: e.ProfileMinutes,
		IngestTimeoutMinutes: e.IngestTimeout, ProfileTimeoutMin: e.ProfileTimeout}
}

func parseStamp(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

type refusalItem struct {
	Step     string  `dynamodbav:"step"`
	Unit     string  `dynamodbav:"unit"`
	UnitName string  `dynamodbav:"unitName"`
	Limit    float64 `dynamodbav:"limitUsd"`
	Used     float64 `dynamodbav:"usedUsd"`
	Estimate float64 `dynamodbav:"estimateUsd"`
	Message  string  `dynamodbav:"message"`
}

func convertCosts(items map[string]costItem, runs map[string]int) []dataset.StepCost {
	if len(items) == 0 {
		return nil
	}
	out := make([]dataset.StepCost, 0, len(items))
	for step, c := range items {
		out = append(out, dataset.StepCost{Step: step, Estimate: c.Estimate, Actual: aws.ToFloat64(c.Actual), HasActual: c.Actual != nil,
			DPUSeconds: c.DPUSeconds, ReservedAt: parseStamp(c.ReservedAt), StartedAt: parseStamp(c.StartedAt), EndedAt: parseStamp(c.EndedAt),
			RunSeconds: c.RunSeconds, Attempt: c.Attempt, Runs: runs[step]})
	}
	slices.SortFunc(out, func(a, b dataset.StepCost) int { return strings.Compare(a.Step, b.Step) })
	return out
}

func convertRefusal(r *refusalItem) *dataset.Refusal {
	if r == nil {
		return nil
	}
	return &dataset.Refusal{Step: r.Step, Unit: r.Unit, UnitName: r.UnitName, Message: r.Message, Limit: r.Limit, Used: r.Used, Estimate: r.Estimate}
}

type uploadItem struct {
	ID        string `dynamodbav:"id"`
	Key       string `dynamodbav:"key"`
	Size      int64  `dynamodbav:"size"`
	PartSize  int64  `dynamodbav:"partSize"`
	PartCount int    `dynamodbav:"partCount"`
}

func convertUpload(m *dataset.MultipartUpload) *uploadItem {
	if m == nil {
		return nil
	}
	return &uploadItem{ID: m.ID, Key: m.Key, Size: m.Size, PartSize: m.PartSize, PartCount: m.PartCount}
}

func (u *uploadItem) convert() *dataset.MultipartUpload {
	if u == nil {
		return nil
	}
	return &dataset.MultipartUpload{ID: u.ID, Key: u.Key, Size: u.Size, PartSize: u.PartSize, PartCount: u.PartCount}
}
