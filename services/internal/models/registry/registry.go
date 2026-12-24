package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	StatusCandidate = "candidate"
	StatusChampion  = "champion"
	StatusRetired   = "retired"
	StatusRejected  = "rejected"
	StatusFailed    = "failed_checks"
	ChampionKey     = "CHAMPION"
	HistoryLimit    = 10
)

var ErrModelNotFound = errors.New("model_not_found")

type Metrics struct {
	K             int     `json:"k" dynamodbav:"k"`
	ValueAtBudget float64 `json:"valueAtBudget" dynamodbav:"valueAtBudget"`
	ChampionValue float64 `json:"championValue" dynamodbav:"championValue"`
	GainAtBudget  float64 `json:"gainAtBudget" dynamodbav:"gainAtBudget"`
	PrecisionAtK  float64 `json:"precisionAtK" dynamodbav:"precisionAtK"`
	AUC           float64 `json:"auc" dynamodbav:"auc"`
	// RuleAUC is the rule baseline's AUC on the same test rows, recorded by brain models.
	RuleAUC   *float64 `json:"ruleAuc,omitempty" dynamodbav:"ruleAuc,omitempty"`
	ReplayAUC *float64 `json:"replayAuc,omitempty" dynamodbav:"replayAuc,omitempty"`
}

type metricsFields Metrics

type storedMetrics struct {
	metricsFields
	OldGainAtBudget *float64 `json:"lift" dynamodbav:"lift"`
}

// UnmarshalDynamoDBAttributeValue reads a map (program models) or a JSON string (brain models, since M36).
func (m *Metrics) UnmarshalDynamoDBAttributeValue(av types.AttributeValue) error {
	var f storedMetrics
	if s, ok := av.(*types.AttributeValueMemberS); ok {
		if err := json.Unmarshal([]byte(s.Value), &f); err != nil {
			return fmt.Errorf("decode model metrics: %w", err)
		}
	} else if err := attributevalue.Unmarshal(av, &f); err != nil {
		return err
	}
	*m = Metrics(f.metricsFields)
	if f.OldGainAtBudget != nil && m.GainAtBudget == 0 {
		m.GainAtBudget = *f.OldGainAtBudget
	}
	return nil
}

type Version struct {
	Version     int     `dynamodbav:"version"`
	Program     string  `dynamodbav:"program"`
	Status      string  `dynamodbav:"status"`
	Metrics     Metrics `dynamodbav:"metrics"`
	ArtifactURI string  `dynamodbav:"artifactUri"`
	TrainedAt   string  `dynamodbav:"trainedAt"`
	Reason      string  `dynamodbav:"reason,omitempty"`
	Recipe      string  `dynamodbav:"recipe,omitempty"`
	Trust       string  `dynamodbav:"trust,omitempty"`
}

type pointerItem struct {
	Version int `dynamodbav:"version"`
}

type DynamoReader interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

type Registry interface {
	GetChampion(ctx context.Context, name string) (Version, bool, error)
	ListVersions(ctx context.Context, name string, limit int) ([]Version, error)
}

type DynamoRegistry struct {
	db    DynamoReader
	table string
}

func NewRegistry(db DynamoReader, table string) *DynamoRegistry {
	return &DynamoRegistry{db: db, table: table}
}

func Key(name string) string { return "MODEL#" + name }

func VersionKey(n int) string { return fmt.Sprintf("VERSION#%06d", n) }

func (r *DynamoRegistry) readItem(ctx context.Context, name, sk string, out any) (bool, error) {
	got, err := r.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(r.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: Key(name)},
			"sk": &types.AttributeValueMemberS{Value: sk},
		},
	})
	if err != nil {
		return false, fmt.Errorf("get model %s %s: %w", name, sk, err)
	}
	if got.Item == nil {
		return false, nil
	}
	if err := attributevalue.UnmarshalMap(got.Item, out); err != nil {
		return false, fmt.Errorf("decode model %s %s: %w", name, sk, err)
	}
	return true, nil
}

func (r *DynamoRegistry) GetChampion(ctx context.Context, name string) (Version, bool, error) {
	var ptr pointerItem
	found, err := r.readItem(ctx, name, ChampionKey, &ptr)
	if err != nil || !found {
		return Version{}, false, err
	}
	var v Version
	found, err = r.readItem(ctx, name, VersionKey(ptr.Version), &v)
	return v, found, err
}

func (r *DynamoRegistry) ListVersions(ctx context.Context, name string, limit int) ([]Version, error) {
	out, err := r.db.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(r.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :v)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: Key(name)},
			":v":  &types.AttributeValueMemberS{Value: "VERSION#"},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(int32(min(max(limit, 1), 100))),
	})
	if err != nil {
		return nil, fmt.Errorf("list model %s: %w", name, err)
	}
	var versions []Version
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &versions); err != nil {
		return nil, fmt.Errorf("decode model %s: %w", name, err)
	}
	return versions, nil
}

func (r *DynamoRegistry) OwnerOfModel(ctx context.Context, name string) (string, error) {
	versions, err := r.ListVersions(ctx, name, 1)
	if err != nil || len(versions) == 0 {
		return "", err
	}
	return versions[0].Program, nil
}
