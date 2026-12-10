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
)

const (
	StatusAwaitingApproval = "awaiting_approval"
	StatusRejected         = "rejected"
	claimAttempts          = 3
	conditionFailed        = "ConditionalCheckFailed"
)

var (
	ErrRunActive           = errors.New("a run of this program version, mode and day is already active")
	ErrNotAwaitingApproval = errors.New("not_awaiting_approval")
)

type ActiveRunError struct {
	RunID string
}

func (e *ActiveRunError) Error() string { return fmt.Sprintf("run %s: %s", e.RunID, ErrRunActive) }

func (e *ActiveRunError) Unwrap() error { return ErrRunActive }

type lockTakenError struct{ holder string }

func (e *lockTakenError) Error() string { return "run lock held by " + e.holder }

func LockKey(r Run) string {
	return fmt.Sprintf("ACTIVE#%s#%06d#%s", r.Mode, r.ProgramVersion, r.RunDay)
}

func IsActive(status string) bool {
	return status == StatusRunning || status == StatusAwaitingApproval
}

func (s *Runs) ClaimRun(ctx context.Context, r Run) error {
	holder := ""
	for range claimAttempts {
		err := s.putWithLock(ctx, r, holder)
		var taken *lockTakenError
		if !errors.As(err, &taken) {
			return err
		}
		active, err := s.isRunActive(ctx, r.ProgramID, taken.holder)
		if err != nil {
			return err
		}
		if active {
			return &ActiveRunError{RunID: taken.holder}
		}
		holder = taken.holder
	}
	return fmt.Errorf("claim run %s: the run lock kept changing: %w", r.RunID, ErrRunActive)
}

func (s *Runs) putWithLock(ctx context.Context, r Run, holder string) error {
	item, err := attributevalue.MarshalMap(buildRunItem(r))
	if err != nil {
		return fmt.Errorf("encode run %s: %w", r.RunID, err)
	}
	lock := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: ProgramKey(r.ProgramID)}, "sk": &types.AttributeValueMemberS{Value: LockKey(r)},
		"runId": &types.AttributeValueMemberS{Value: r.RunID},
	}
	lockPut := &types.Put{TableName: aws.String(s.table), Item: lock, ConditionExpression: aws.String("attribute_not_exists(sk)")}
	if holder != "" {
		lockPut.ConditionExpression = aws.String("runId = :holder")
		lockPut.ExpressionAttributeValues = map[string]types.AttributeValue{":holder": &types.AttributeValueMemberS{Value: holder}}
	}
	_, err = s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: lockPut},
		{Put: &types.Put{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(sk)")}},
	}})
	return s.explainClaimError(ctx, r, err)
}

func (s *Runs) explainClaimError(ctx context.Context, r Run, err error) error {
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) {
		if err != nil {
			return fmt.Errorf("claim run %s: %w", r.RunID, err)
		}
		return nil
	}
	reasons := cancelled.CancellationReasons
	if len(reasons) > 1 && aws.ToString(reasons[1].Code) == conditionFailed {
		return fmt.Errorf("claim run %s: %w", r.RunID, ErrRunExists)
	}
	if len(reasons) == 0 || aws.ToString(reasons[0].Code) != conditionFailed {
		return fmt.Errorf("claim run %s: %w", r.RunID, err)
	}
	holder, err := s.readLockHolder(ctx, r)
	if err != nil {
		return err
	}
	return &lockTakenError{holder: holder}
}

func (s *Runs) readLockHolder(ctx context.Context, r Run) (string, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: ProgramKey(r.ProgramID)}, "sk": &types.AttributeValueMemberS{Value: LockKey(r)}},
	})
	if err != nil {
		return "", fmt.Errorf("read the run lock of %s: %w", r.ProgramID, err)
	}
	v, _ := out.Item["runId"].(*types.AttributeValueMemberS)
	if v == nil {
		return "", nil
	}
	return v.Value, nil
}

func (s *Runs) isRunActive(ctx context.Context, programID, runID string) (bool, error) {
	if runID == "" {
		return false, nil
	}
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, "sk": &types.AttributeValueMemberS{Value: RunKey(runID)}},
	})
	if err != nil {
		return false, fmt.Errorf("read run %s: %w", runID, err)
	}
	status, _ := out.Item["status"].(*types.AttributeValueMemberS)
	return status != nil && IsActive(status.Value), nil
}

func (s *Runs) FindApproval(ctx context.Context, programID string, version int) (Run, bool, error) {
	in := &dynamodb.QueryInput{
		TableName:                aws.String(s.table),
		KeyConditionExpression:   aws.String("pk = :pk AND begins_with(sk, :run)"),
		FilterExpression:         aws.String("#m = :live AND programVersion = :v AND attribute_exists(approvedBy)"),
		ExpressionAttributeNames: map[string]string{"#m": "mode"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, ":run": &types.AttributeValueMemberS{Value: "RUN#"},
			":live": &types.AttributeValueMemberS{Value: ModeLive}, ":v": &types.AttributeValueMemberN{Value: fmt.Sprint(version)},
		},
		ConsistentRead: aws.Bool(true),
	}
	for {
		out, err := s.client.Query(ctx, in)
		if err != nil {
			return Run{}, false, fmt.Errorf("find an approved run of %s version %d: %w", programID, version, err)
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

func (s *Runs) ApproveRun(ctx context.Context, runID, by, via string, at time.Time) (Run, error) {
	return s.decideRun(ctx, runID, "SET #s = :to, approvedBy = :by, approvedVia = :via, approvedAt = :at", StatusRunning, by, via, at)
}

func (s *Runs) RejectRun(ctx context.Context, runID, by, via string, at time.Time) (Run, error) {
	return s.decideRun(ctx, runID, "SET #s = :to, rejectedBy = :by, rejectedVia = :via, finishedAt = :at", StatusRejected, by, via, at)
}

func (s *Runs) decideRun(ctx context.Context, runID, update, to, by, via string, at time.Time) (Run, error) {
	r, err := s.GetRun(ctx, runID)
	if err != nil {
		return Run{}, err
	}
	out, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                aws.String(s.table),
		Key:                      map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: ProgramKey(r.ProgramID)}, "sk": &types.AttributeValueMemberS{Value: RunKey(runID)}},
		UpdateExpression:         aws.String(update),
		ConditionExpression:      aws.String("#s = :waiting"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":to": &types.AttributeValueMemberS{Value: to}, ":waiting": &types.AttributeValueMemberS{Value: StatusAwaitingApproval},
			":by": &types.AttributeValueMemberS{Value: by}, ":at": &types.AttributeValueMemberS{Value: at.UTC().Format(time.RFC3339)},
			":via": &types.AttributeValueMemberS{Value: via},
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	var conflict *types.ConditionalCheckFailedException
	if errors.As(err, &conflict) {
		return Run{}, fmt.Errorf("decide run %s with status %s: %w", runID, r.Status, ErrNotAwaitingApproval)
	}
	if err != nil {
		return Run{}, fmt.Errorf("decide run %s: %w", runID, err)
	}
	return convertRunItem(out.Attributes)
}
