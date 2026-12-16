package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	reservationsKey = "RESERVATIONS"
	reservationDays = 40
)

func UnitBudgetKey(unit, kind string) string { return "BUDGET#UNIT#" + unit + "#" + kind }

func ReservationKey(id string) string { return "RESERVE#" + id }

func toMicro(usd float64) int64 { return int64(math.Ceil(usd * microPerUSD)) }

func fromMicro(n int64) float64 { return float64(n) / microPerUSD }

func number(n int64) *types.AttributeValueMemberN {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)}
}

func budgetItemKey(unit, kind, month string) map[string]types.AttributeValue {
	return itemKey(UnitBudgetKey(unit, kind), "MONTH#"+month)
}

type budgetItem struct {
	Spent    int64 `dynamodbav:"spent"`
	Reserved int64 `dynamodbav:"reserved"`
}

func (s *Orgs) ReadBudgets(ctx context.Context, units []string, kind, month string) (map[string]org.Budget, error) {
	out := make(map[string]org.Budget, len(units))
	for _, u := range units {
		got, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: budgetItemKey(u, kind, month), ConsistentRead: aws.Bool(true)})
		if err != nil {
			return nil, fmt.Errorf("read the %s budget of %s: %w", kind, u, err)
		}
		var it budgetItem
		if err := attributevalue.UnmarshalMap(got.Item, &it); err != nil {
			return nil, fmt.Errorf("decode the %s budget of %s: %w", kind, u, err)
		}
		out[u] = org.Budget{Spent: fromMicro(it.Spent), Reserved: fromMicro(it.Reserved)}
	}
	return out, nil
}

func (s *Orgs) addTo(unit, kind, month string, spent, reserved int64, limit *float64, cost int64) types.TransactWriteItem {
	u := &types.Update{TableName: aws.String(s.table), Key: budgetItemKey(unit, kind, month),
		UpdateExpression:          aws.String("ADD spent :s, reserved :r, used :u"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":s": number(spent), ":r": number(reserved), ":u": number(spent + reserved)}}
	if limit != nil {
		u.ConditionExpression = aws.String("attribute_not_exists(used) OR used <= :max")
		u.ExpressionAttributeValues[":max"] = number(toMicro(*limit) - cost)
	}
	return types.TransactWriteItem{Update: u}
}

type reservationItem struct {
	PK     string   `dynamodbav:"pk"`
	SK     string   `dynamodbav:"sk"`
	Kind   string   `dynamodbav:"kind"`
	Month  string   `dynamodbav:"month"`
	Units  []string `dynamodbav:"units"`
	Amount int64    `dynamodbav:"amount"`
	Until  string   `dynamodbav:"until"`
	GSI1PK string   `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK string   `dynamodbav:"gsi1sk,omitempty"`
	TTL    int64    `dynamodbav:"ttl"`
}

// Reserve adds a Glue start's largest cost to every unit on its path in one transaction, each limited unit only while
// the cost fits; a unit whose condition fails is named.
func (s *Orgs) Reserve(ctx context.Context, r org.Reservation) (string, error) {
	cost := toMicro(r.Amount)
	writes := make([]types.TransactWriteItem, 0, len(r.Units)+1)
	for _, u := range r.Units {
		var limit *float64
		if v, ok := r.Limits[u]; ok {
			limit = &v
		}
		writes = append(writes, s.addTo(u, r.Kind, r.Month, 0, cost, limit, cost))
	}
	raw, err := attributevalue.MarshalMap(reservationItem{PK: ReservationKey(r.ID), SK: metaSK, Kind: r.Kind, Month: r.Month, Units: r.Units, Amount: cost,
		Until: formatTime(r.Until), GSI1PK: reservationsKey, GSI1SK: r.ID, TTL: r.Until.Add(reservationDays * 24 * time.Hour).Unix()})
	if err != nil {
		return "", fmt.Errorf("encode reservation: %w", err)
	}
	writes = append(writes, types.TransactWriteItem{Put: &types.Put{TableName: aws.String(s.table), Item: raw, ConditionExpression: aws.String("attribute_not_exists(pk)")}})
	_, err = s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) {
		for i, reason := range cancelled.CancellationReasons {
			if aws.ToString(reason.Code) == conditionFailed && i < len(r.Units) {
				return r.Units[i], nil
			}
		}
		return "", fmt.Errorf("reserve %s: %w", r.ID, org.ErrConflict)
	}
	if err != nil {
		return "", fmt.Errorf("reserve %s: %w", r.ID, err)
	}
	return "", nil
}

func (s *Orgs) readReservation(ctx context.Context, id string) (reservationItem, bool, error) {
	var it reservationItem
	found, err := s.get(ctx, ReservationKey(id), metaSK, &it)
	return it, found && it.GSI1PK != "", err
}

// Settle moves the real cost to spent and closes the reservation; a closed one is left as it is.
func (s *Orgs) Settle(ctx context.Context, id string, cost float64) error {
	return s.close(ctx, id, toMicro(cost))
}

// Release closes a reservation with no spend.
func (s *Orgs) Release(ctx context.Context, id string) error { return s.close(ctx, id, 0) }

func (s *Orgs) close(ctx context.Context, id string, spent int64) error {
	it, open, err := s.readReservation(ctx, id)
	if err != nil || !open {
		return err
	}
	writes := make([]types.TransactWriteItem, 0, len(it.Units)+1)
	for _, u := range it.Units {
		writes = append(writes, s.addTo(u, it.Kind, it.Month, spent, -it.Amount, nil, 0))
	}
	writes = append(writes, types.TransactWriteItem{Update: &types.Update{TableName: aws.String(s.table), Key: itemKey(ReservationKey(id), metaSK),
		UpdateExpression:          aws.String("SET spent = :s REMOVE gsi1pk, gsi1sk"),
		ConditionExpression:       aws.String("attribute_exists(gsi1pk)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":s": number(spent)}}})
	_, err = s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("close reservation %s: %w", id, err)
	}
	return nil
}

func (s *Orgs) ListReservations(ctx context.Context) ([]org.Reservation, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", reservationsKey))
	if err != nil {
		return nil, fmt.Errorf("list reservations: %w", err)
	}
	var rows []reservationItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode reservations: %w", err)
	}
	out := make([]org.Reservation, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, org.Reservation{ID: r.GSI1SK, Kind: r.Kind, Month: r.Month, Units: r.Units, Amount: fromMicro(r.Amount), Until: parseTime(r.Until)})
	}
	return out, nil
}

// AddSpend adds a real cost to every unit on a path in one transaction.
func (s *Orgs) AddSpend(ctx context.Context, units []string, kind, month string, usd float64) error {
	cost := toMicro(usd)
	if cost <= 0 || len(units) == 0 {
		return nil
	}
	writes := make([]types.TransactWriteItem, 0, len(units))
	for _, u := range units {
		writes = append(writes, s.addTo(u, kind, month, cost, 0, nil, 0))
	}
	if _, err := s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes}); err != nil {
		return fmt.Errorf("add %s spend: %w", kind, err)
	}
	return nil
}
