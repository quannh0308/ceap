package modelrecipe

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	ModeRun      = "run"
	ModePractice = "practice"
	ModeTrial    = "trial"
	ModeSingle   = "single"

	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
	TriggerEvent    = "event"

	RunRunning = "running"
	RunWaiting = "waiting"
	RunExpired = "expired"
	RunPassed  = "passed"
	RunFailed  = "failed"
	RunResumed = "resumed"

	FlowSlots     = 4
	FailsToPause  = 3
	WaitDays      = 7
	SlotHoldHours = 12
	flowsKey      = "FLOWS"
	slotPrefix    = "SLOT#"
)

var (
	Modes        = []string{ModeRun, ModePractice, ModeTrial, ModeSingle}
	ErrNoSlot    = errors.New("all recipe flow slots are taken")
	ErrNotLive   = errors.New("a score flow runs only on the live recipe version")
	ErrPointer   = errors.New("the live model changed since this list was made; run it again")
	ErrExpired   = errors.New("expired: no one approved in 7 days")
	ErrNotParked = errors.New("the run is not waiting")
)

type Resume struct {
	RunID string `json:"runId" dynamodbav:"runId"`
	Block string `json:"block" dynamodbav:"block"`
}

type FlowInput struct {
	RecipeID      string    `json:"recipeId" dynamodbav:"recipeId"`
	Flow          string    `json:"flow" dynamodbav:"flow"`
	RecipeVersion int       `json:"recipeVersion" dynamodbav:"recipeVersion"`
	ModelVersion  int       `json:"modelVersion" dynamodbav:"modelVersion"`
	RunID         string    `json:"runId" dynamodbav:"runId"`
	RunDay        string    `json:"runDay" dynamodbav:"runDay"`
	Origin        string    `json:"origin,omitempty" dynamodbav:"origin,omitempty"`
	Mode          string    `json:"mode" dynamodbav:"mode"`
	Trigger       string    `json:"trigger" dynamodbav:"trigger"`
	Block         string    `json:"block,omitempty" dynamodbav:"block,omitempty"`
	Resume        *Resume   `json:"resume,omitempty" dynamodbav:"resume,omitempty"`
	Stub          *StubPlan `json:"stub,omitempty" dynamodbav:"stub,omitempty"`
}

type StubPlan struct {
	TransientFails map[string]int `json:"transientFails,omitempty" dynamodbav:"transientFails,omitempty"`
	Permanent      string         `json:"permanent,omitempty" dynamodbav:"permanent,omitempty"`
	UndeclaredRead string         `json:"undeclaredRead,omitempty" dynamodbav:"undeclaredRead,omitempty"`
}

type Approval struct {
	By string    `json:"by" dynamodbav:"by"`
	At time.Time `json:"at" dynamodbav:"at"`
}

type BlockState struct {
	State     string  `json:"state" dynamodbav:"state"`
	OutputKey string  `json:"outputKey,omitempty" dynamodbav:"outputKey,omitempty"`
	CostUSD   float64 `json:"costUsd" dynamodbav:"costUsd"`
	In        int64   `json:"in" dynamodbav:"in"`
	Out       int64   `json:"out" dynamodbav:"out"`
	Rejected  int64   `json:"rejected" dynamodbav:"rejected"`
	Sentence  string  `json:"sentence,omitempty" dynamodbav:"sentence,omitempty"`
}

type Run struct {
	Flow         string                `json:"flow" dynamodbav:"flow"`
	RunID        string                `json:"runId" dynamodbav:"runId"`
	State        string                `json:"state" dynamodbav:"state"`
	Input        FlowInput             `json:"input" dynamodbav:"input"`
	Blocks       map[string]BlockState `json:"blocks" dynamodbav:"blocks"`
	WaitingBlock string                `json:"waitingBlock,omitempty" dynamodbav:"waitingBlock,omitempty"`
	WaitExpires  *time.Time            `json:"waitExpires,omitempty" dynamodbav:"waitExpires,omitempty"`
	Pointer      Pointer               `json:"pointer" dynamodbav:"pointer"`
	Error        string                `json:"error,omitempty" dynamodbav:"error,omitempty"`
	Approval     *Approval             `json:"approval,omitempty" dynamodbav:"approval,omitempty"`
	StartedAt    time.Time             `json:"startedAt" dynamodbav:"startedAt"`
	EndedAt      *time.Time            `json:"endedAt,omitempty" dynamodbav:"endedAt,omitempty"`
}

func runKey(flow, runID string) string { return RunPrefix + flow + "#" + runID }

func (s *Store) StartRun(ctx context.Context, in FlowInput, live Pointer) (Run, error) {
	r := Run{Flow: in.Flow, RunID: in.RunID, State: RunRunning, Input: in, Blocks: map[string]BlockState{}, Pointer: live, StartedAt: s.Now().UTC()}
	return r, s.putNew(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), r)
}

func (s *Store) GetRun(ctx context.Context, recipeID, flow, runID string) (Run, error) {
	var r Run
	err := s.get(ctx, RecipePrefix+recipeID, runKey(flow, runID), &r)
	return r, err
}

func (s *Store) Runs(ctx context.Context, recipeID string, limit int32) ([]Run, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, RunPrefix, false, limit)
	if err != nil {
		return nil, err
	}
	var out []Run
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

func (s *Store) update(ctx context.Context, pk, sk, expr string, names map[string]string, values map[string]any) error {
	vals, err := attributevalue.MarshalMap(values)
	if err != nil {
		return fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	in := &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(pk, sk), UpdateExpression: aws.String(expr), ExpressionAttributeValues: vals}
	if len(names) > 0 {
		in.ExpressionAttributeNames = names
	}
	if _, err := s.db.UpdateItem(ctx, in); err != nil {
		return fmt.Errorf("update %s/%s: %w", pk, sk, err)
	}
	return nil
}

func (s *Store) SetBlock(ctx context.Context, in FlowInput, block string, st BlockState) error {
	return s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET blocks.#b = :s", map[string]string{"#b": block}, map[string]any{":s": st})
}

func (s *Store) ParkRun(ctx context.Context, in FlowInput, block string) (time.Time, error) {
	expires := s.Now().UTC().Add(WaitDays * 24 * time.Hour)
	err := s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET #s = :s, waitingBlock = :b, waitExpires = :e",
		map[string]string{"#s": "state"}, map[string]any{":s": RunWaiting, ":b": block, ":e": expires})
	return expires, err
}

func (s *Store) FinishRun(ctx context.Context, in FlowInput, state, reason string) error {
	return s.update(ctx, RecipePrefix+in.RecipeID, runKey(in.Flow, in.RunID), "SET #s = :s, #e = :e, endedAt = :t",
		map[string]string{"#s": "state", "#e": "error"}, map[string]any{":s": state, ":e": reason, ":t": s.Now().UTC()})
}

func (s *Store) ResumeInput(ctx context.Context, recipeID, flow, runID, newRunID string) (FlowInput, error) {
	run, err := s.GetRun(ctx, recipeID, flow, runID)
	if err != nil {
		return FlowInput{}, err
	}
	if run.State != RunWaiting {
		return FlowInput{}, fmt.Errorf("%w: it is %s", ErrNotParked, run.State)
	}
	if run.WaitExpires != nil && s.Now().After(*run.WaitExpires) {
		return FlowInput{}, errors.Join(ErrExpired, s.FinishRun(ctx, run.Input, RunExpired, ErrExpired.Error()))
	}
	live, err := s.GetLive(ctx, recipeID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return FlowInput{}, err
	}
	if (Pointer{live.RecipeVersion, live.Champion.Version}) != run.Pointer {
		return FlowInput{}, ErrPointer
	}
	in := run.Input
	in.RunID, in.Trigger, in.Resume = newRunID, TriggerManual, &Resume{RunID: runID, Block: run.WaitingBlock}
	return in, s.FinishRun(ctx, run.Input, RunResumed, "resumed as "+newRunID)
}

func (s *Store) ApproveRun(ctx context.Context, recipeID, flow, runID, by string) error {
	run, err := s.GetRun(ctx, recipeID, flow, runID)
	if err != nil {
		return err
	}
	if run.State != RunWaiting {
		return fmt.Errorf("%w: it is %s", ErrNotParked, run.State)
	}
	return s.update(ctx, RecipePrefix+recipeID, runKey(flow, runID), "SET approval = :a", nil, map[string]any{":a": Approval{By: by, At: s.Now().UTC()}})
}

type Fails struct {
	Count  int  `json:"count" dynamodbav:"count"`
	Paused bool `json:"paused" dynamodbav:"paused"`
}

func (s *Store) GetFails(ctx context.Context, recipeID, flow string) (Fails, error) {
	var f Fails
	err := s.get(ctx, RecipePrefix+recipeID, FailsPrefix+flow, &f)
	if errors.Is(err, ErrNotFound) {
		return Fails{}, nil
	}
	return f, err
}

func (s *Store) CountFailure(ctx context.Context, recipeID, flow string) (Fails, error) {
	f, err := s.GetFails(ctx, recipeID, flow)
	if err != nil {
		return Fails{}, err
	}
	f.Count++
	f.Paused = f.Paused || f.Count >= FailsToPause
	return f, s.update(ctx, RecipePrefix+recipeID, FailsPrefix+flow, "SET #c = :c, paused = :p", map[string]string{"#c": "count"}, map[string]any{":c": f.Count, ":p": f.Paused})
}

func (s *Store) ClearFailures(ctx context.Context, recipeID, flow string) error {
	return s.update(ctx, RecipePrefix+recipeID, FailsPrefix+flow, "SET #c = :c, paused = :p", map[string]string{"#c": "count"}, map[string]any{":c": 0, ":p": false})
}

type slotItem struct {
	Holder    string `dynamodbav:"holder"`
	RecipeID  string `dynamodbav:"recipeId"`
	ExpiresAt int64  `dynamodbav:"expiresAt"`
}

func (s *Store) ClaimSlot(ctx context.Context, execution, recipeID string) (int, error) {
	now := s.Now().Unix()
	for n := 1; n <= FlowSlots; n++ {
		item, err := attributevalue.MarshalMap(slotItem{Holder: execution, RecipeID: recipeID, ExpiresAt: now + SlotHoldHours*3600})
		if err != nil {
			return 0, fmt.Errorf("encode a flow slot: %w", err)
		}
		item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: flowsKey}, &types.AttributeValueMemberS{Value: slotPrefix + strconv.Itoa(n)}
		_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item,
			ConditionExpression:       aws.String("attribute_not_exists(sk) OR expiresAt < :now OR holder = :me"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":now": &types.AttributeValueMemberN{Value: strconv.FormatInt(now, 10)}, ":me": &types.AttributeValueMemberS{Value: execution}}})
		var taken *types.ConditionalCheckFailedException
		if errors.As(err, &taken) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("claim flow slot %d: %w", n, err)
		}
		return n, nil
	}
	return 0, ErrNoSlot
}

func (s *Store) ReleaseSlot(ctx context.Context, execution string) error {
	for n := 1; n <= FlowSlots; n++ {
		_, err := s.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: key(flowsKey, slotPrefix+strconv.Itoa(n)),
			ConditionExpression: aws.String("holder = :me"), ExpressionAttributeValues: map[string]types.AttributeValue{":me": &types.AttributeValueMemberS{Value: execution}}})
		var other *types.ConditionalCheckFailedException
		if err != nil && !errors.As(err, &other) {
			return fmt.Errorf("release flow slot %d: %w", n, err)
		}
	}
	return nil
}

func (s *Store) Slots(ctx context.Context) (map[int]string, error) {
	items, err := s.query(ctx, flowsKey, slotPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	now := s.Now().Unix()
	out := map[int]string{}
	for _, it := range items {
		var sl slotItem
		if err := attributevalue.UnmarshalMap(it, &sl); err != nil {
			return nil, fmt.Errorf("decode a flow slot: %w", err)
		}
		if sl.ExpiresAt >= now {
			out[parseSuffix(str(it["sk"]), slotPrefix)] = sl.Holder
		}
	}
	return out, nil
}

func str(av types.AttributeValue) string {
	if s, ok := av.(*types.AttributeValueMemberS); ok {
		return s.Value
	}
	return ""
}
