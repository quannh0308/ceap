package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
)

// Costs writes each gated step's estimate, actual cost and refusal on the item the step belongs to.
type Costs struct {
	client DynamoAPI
	table  string
}

func NewCosts(client DynamoAPI, table string) *Costs { return &Costs{client: client, table: table} }

func usdValue(v float64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatFloat(v, 'f', 6, 64)}
}

func numberValue(n int) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.Itoa(n)}
}

func (c *Costs) update(ctx context.Context, pk, sk, expr, cond string, names map[string]string, values map[string]types.AttributeValue) error {
	in := &dynamodb.UpdateItemInput{TableName: aws.String(c.table), Key: itemKey(pk, sk), UpdateExpression: aws.String(expr),
		ConditionExpression: aws.String(cond), ExpressionAttributeValues: values}
	if len(names) > 0 {
		in.ExpressionAttributeNames = names
	}
	_, err := c.client.UpdateItem(ctx, in)
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("write the cost of %s %s: %w", pk, sk, err)
	}
	return nil
}

// RecordEstimate keeps a step's reservation, its estimate and when it was reserved, and counts how often the step was reserved on the item.
func (c *Costs) RecordEstimate(ctx context.Context, pk, sk, step, reservation string, usd float64, at time.Time) error {
	empty := map[string]types.AttributeValue{":e": &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{}}}
	if err := c.update(ctx, pk, sk, "SET costs = if_not_exists(costs, :e), runcount = if_not_exists(runcount, :e)", "attribute_exists(pk)", nil, empty); err != nil {
		return err
	}
	entry := &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{"estimateUsd": usdValue(usd), "reservation": stringValue(reservation),
		"reservedAt": stringValue(formatTime(at))}}
	return c.update(ctx, pk, sk, "SET costs.#s = :v, runcount.#s = if_not_exists(runcount.#s, :z) + :one REMOVE refusal", "attribute_exists(costs)",
		map[string]string{"#s": step}, map[string]types.AttributeValue{":v": entry, ":z": numberValue(0), ":one": numberValue(1)})
}

// RecordActual keeps what a step cost and, when known, when it started and ended, how long it ran and its attempt.
func (c *Costs) RecordActual(ctx context.Context, pk, sk, step string, a gate.Actual) error {
	expr := "SET costs.#s.actualUsd = :a, costs.#s.dpuSeconds = :d"
	values := map[string]types.AttributeValue{":a": usdValue(a.USD), ":d": usdValue(a.DPUSeconds)}
	if !a.StartedAt.IsZero() {
		expr += ", costs.#s.startedAt = :st"
		values[":st"] = stringValue(formatTime(a.StartedAt))
	}
	if !a.EndedAt.IsZero() {
		expr += ", costs.#s.endedAt = :en"
		values[":en"] = stringValue(formatTime(a.EndedAt))
	}
	if a.RunSeconds > 0 {
		expr += ", costs.#s.runSeconds = :rs, costs.#s.attempt = :at"
		values[":rs"], values[":at"] = numberValue(a.RunSeconds), numberValue(a.Attempt)
	}
	return c.update(ctx, pk, sk, expr, "attribute_exists(costs.#s)", map[string]string{"#s": step}, values)
}

func (c *Costs) RecordRefusal(ctx context.Context, pk, sk string, r gate.BudgetRefused, at time.Time) error {
	v := &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{
		"step": stringValue(r.Step), "unit": stringValue(r.Unit), "unitName": stringValue(r.UnitName), "limitUsd": usdValue(r.Limit),
		"usedUsd": usdValue(r.Used), "estimateUsd": usdValue(r.Estimate), "message": stringValue(r.Message), "at": stringValue(formatTime(at)),
	}}
	return c.update(ctx, pk, sk, "SET refusal = :r", "attribute_exists(pk)", nil, map[string]types.AttributeValue{":r": v})
}
