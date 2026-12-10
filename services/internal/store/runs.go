package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/chooser"
)

const (
	RunIndex      = "gsi1"
	RunSortValue  = "RUN"
	StatusRunning = "running"
	ModeDryRun    = "dry_run"
	ModeLive      = "live"
)

var (
	ErrRunNotFound = errors.New("run not found")
	ErrRunExists   = errors.New("run id already stored")
)

type Run struct {
	RunID, ProgramID, Mode, Status, RunDay, ErrorCode, ErrorMessage string
	ProgramVersion, DatasetVersion, DatasetRows                     int
	StartedAt, FinishedAt                                           time.Time
	Preview                                                         *chooser.Preview
}

type RunStore interface {
	PutRun(ctx context.Context, r Run) error
	GetRun(ctx context.Context, runID string) (Run, error)
	FindRunningRun(ctx context.Context, programID string, version int, mode, runDay string) (Run, bool, error)
	UpdateRunStatus(ctx context.Context, runID, status string, p *chooser.Preview, errCode, errMsg string) error
}

type runItem struct {
	PK             string           `dynamodbav:"pk"`
	SK             string           `dynamodbav:"sk"`
	GSI1PK         string           `dynamodbav:"gsi1pk"`
	GSI1SK         string           `dynamodbav:"gsi1sk"`
	RunID          string           `dynamodbav:"runId"`
	ProgramID      string           `dynamodbav:"programId"`
	ProgramVersion int              `dynamodbav:"programVersion"`
	DatasetVersion int              `dynamodbav:"datasetVersion"`
	DatasetRows    int              `dynamodbav:"datasetRows"`
	Mode           string           `dynamodbav:"mode"`
	Status         string           `dynamodbav:"status"`
	RunDay         string           `dynamodbav:"runDay"`
	StartedAt      string           `dynamodbav:"startedAt"`
	FinishedAt     string           `dynamodbav:"finishedAt,omitempty"`
	ErrorCode      string           `dynamodbav:"errorCode,omitempty"`
	ErrorMessage   string           `dynamodbav:"errorMessage,omitempty"`
	Preview        *chooser.Preview `dynamodbav:"preview,omitempty"`
}

type Runs struct {
	client DynamoAPI
	table  string
}

func NewRuns(client DynamoAPI, table string) *Runs {
	return &Runs{client: client, table: table}
}

func RunKey(runID string) string { return "RUN#" + runID }

func (s *Runs) PutRun(ctx context.Context, r Run) error {
	item := runItem{
		PK: ProgramKey(r.ProgramID), SK: RunKey(r.RunID), GSI1PK: RunKey(r.RunID), GSI1SK: RunSortValue,
		RunID: r.RunID, ProgramID: r.ProgramID, ProgramVersion: r.ProgramVersion, DatasetVersion: r.DatasetVersion,
		DatasetRows: r.DatasetRows, Mode: r.Mode, Status: r.Status, RunDay: r.RunDay,
		StartedAt: r.StartedAt.UTC().Format(time.RFC3339), Preview: r.Preview,
	}
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode run %s: %w", r.RunID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: av, ConditionExpression: aws.String("attribute_not_exists(sk)"),
	})
	var conflict *types.ConditionalCheckFailedException
	if errors.As(err, &conflict) {
		return fmt.Errorf("put run %s: %w", r.RunID, ErrRunExists)
	}
	if err != nil {
		return fmt.Errorf("put run %s: %w", r.RunID, err)
	}
	return nil
}

func (s *Runs) GetRun(ctx context.Context, runID string) (Run, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		IndexName:              aws.String(RunIndex),
		KeyConditionExpression: aws.String("gsi1pk = :pk AND gsi1sk = :sk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: RunKey(runID)},
			":sk": &types.AttributeValueMemberS{Value: RunSortValue},
		},
		Limit: aws.Int32(1),
	})
	if err != nil {
		return Run{}, fmt.Errorf("query run %s: %w", runID, err)
	}
	if len(out.Items) == 0 {
		return Run{}, fmt.Errorf("run %s: %w", runID, ErrRunNotFound)
	}
	return convertRunItem(out.Items[0])
}

func (s *Runs) FindRunningRun(ctx context.Context, programID string, version int, mode, runDay string) (Run, bool, error) {
	in := &dynamodb.QueryInput{
		TableName:                aws.String(s.table),
		KeyConditionExpression:   aws.String("pk = :pk AND begins_with(sk, :run)"),
		FilterExpression:         aws.String("#s = :running AND programVersion = :v AND #m = :mode AND runDay = :day"),
		ExpressionAttributeNames: map[string]string{"#s": "status", "#m": "mode"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, ":run": &types.AttributeValueMemberS{Value: "RUN#"},
			":running": &types.AttributeValueMemberS{Value: StatusRunning}, ":v": &types.AttributeValueMemberN{Value: fmt.Sprint(version)},
			":mode": &types.AttributeValueMemberS{Value: mode}, ":day": &types.AttributeValueMemberS{Value: runDay},
		},
		ConsistentRead: aws.Bool(true),
	}
	for {
		out, err := s.client.Query(ctx, in)
		if err != nil {
			return Run{}, false, fmt.Errorf("find running run of %s: %w", programID, err)
		}
		if len(out.Items) > 0 {
			r, err := convertRunItem(out.Items[0])
			return r, err == nil, err
		}
		if len(out.LastEvaluatedKey) == 0 {
			return Run{}, false, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func (s *Runs) UpdateRunStatus(ctx context.Context, runID, status string, p *chooser.Preview, errCode, errMsg string) error {
	r, err := s.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	update := "SET #s = :s"
	values := map[string]types.AttributeValue{":s": &types.AttributeValueMemberS{Value: status}}
	if p != nil {
		av, err := attributevalue.Marshal(p)
		if err != nil {
			return fmt.Errorf("encode preview of run %s: %w", runID, err)
		}
		update, values[":p"] = update+", preview = :p", av
	}
	if errCode != "" {
		update += ", errorCode = :c, errorMessage = :m"
		values[":c"], values[":m"] = &types.AttributeValueMemberS{Value: errCode}, &types.AttributeValueMemberS{Value: errMsg}
	}
	_, err = s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(s.table),
		Key:                       map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: ProgramKey(r.ProgramID)}, "sk": &types.AttributeValueMemberS{Value: RunKey(runID)}},
		UpdateExpression:          aws.String(update),
		ConditionExpression:       aws.String("attribute_exists(sk)"),
		ExpressionAttributeNames:  map[string]string{"#s": "status"},
		ExpressionAttributeValues: values,
	})
	if err != nil {
		return fmt.Errorf("update run %s: %w", runID, err)
	}
	return nil
}

func convertRunItem(raw map[string]types.AttributeValue) (Run, error) {
	var item runItem
	if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
		return Run{}, fmt.Errorf("decode run: %w", err)
	}
	started, err := time.Parse(time.RFC3339, item.StartedAt)
	if err != nil {
		return Run{}, fmt.Errorf("decode run %s startedAt: %w", item.RunID, err)
	}
	r := Run{
		RunID: item.RunID, ProgramID: item.ProgramID, Mode: item.Mode, Status: item.Status, RunDay: item.RunDay,
		ErrorCode: item.ErrorCode, ErrorMessage: item.ErrorMessage, ProgramVersion: item.ProgramVersion,
		DatasetVersion: item.DatasetVersion, DatasetRows: item.DatasetRows, StartedAt: started, Preview: item.Preview,
	}
	if item.FinishedAt != "" {
		if r.FinishedAt, err = time.Parse(time.RFC3339, item.FinishedAt); err != nil {
			return Run{}, fmt.Errorf("decode run %s finishedAt: %w", item.RunID, err)
		}
	}
	return r, nil
}
