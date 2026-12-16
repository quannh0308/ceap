package arbiter

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeDynamo struct {
	transact *dynamodb.TransactWriteItemsInput
	txErr    error
	putErr   error
	puts     int
	stored   map[string]types.AttributeValue
	getErr   error
}

func (f *fakeDynamo) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	f.transact = in
	return &dynamodb.TransactWriteItemsOutput{}, f.txErr
}

func (f *fakeDynamo) PutItem(_ context.Context, _ *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.puts++
	return &dynamodb.PutItemOutput{}, f.putErr
}

func (f *fakeDynamo) GetItem(_ context.Context, _ *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.stored}, f.getErr
}

func cancelWith(codes ...string) error {
	reasons := make([]types.CancellationReason, len(codes))
	for i, c := range codes {
		reasons[i] = types.CancellationReason{Code: aws.String(c)}
	}
	return &types.TransactionCanceledException{CancellationReasons: reasons}
}

func sampleReservation() Reservation {
	a := store.Action{RunID: "r1", ActionID: "a1", ProgramID: "review-request", Kind: "ask", Status: "allowed", PersonKey: "p1"}
	return Reservation{Day: "2026-12-09", Keys: []BudgetKey{{PK: "BUDGET#shared#person:p1", Cap: 1}, {PK: "BUDGET#review-request#owner:p1", Cap: 20}}, Action: a}
}

func storedAction(status string) map[string]types.AttributeValue {
	item, _ := store.MarshalAction(&store.Action{RunID: "r1", ActionID: "a1", Status: status})
	return item
}

func TestReserveBuildsOneTransaction(t *testing.T) {
	db := &fakeDynamo{}
	out, err := NewDynamoBudgets(db, "t").Reserve(context.Background(), sampleReservation())
	if err != nil || !out.OK {
		t.Fatalf("out %+v, err %v", out, err)
	}
	items := db.transact.TransactItems
	if len(items) != 3 || items[2].Put == nil || aws.ToString(items[2].Put.ConditionExpression) != notExists {
		t.Fatalf("items %+v", items)
	}
	u := items[1].Update
	limit := u.ExpressionAttributeValues[":cap"].(*types.AttributeValueMemberN).Value
	ttl := u.ExpressionAttributeValues[":ttl"].(*types.AttributeValueMemberN).Value
	sk := u.Key["sk"].(*types.AttributeValueMemberS).Value
	if aws.ToString(u.ConditionExpression) != "attribute_not_exists(#used) OR #used < :cap" || limit != "20" || sk != "DAY#2026-12-09" || ttl != "1797465600" {
		t.Fatalf("update %+v cap %s ttl %s sk %s", u, limit, ttl, sk)
	}
}

func TestReserveExplainsCancellations(t *testing.T) {
	cases := []struct {
		name   string
		txErr  error
		stored map[string]types.AttributeValue
		want   Outcome
		err    error
	}{
		{"second key full", cancelWith("None", codeConditionFailed, "None"), nil, Outcome{Full: "BUDGET#review-request#owner:p1"}, nil},
		{"action exists", cancelWith("None", "None", codeConditionFailed), storedAction("deferred"), Outcome{Exists: true, Status: "deferred"}, nil},
		{"conflict", cancelWith("None", codeConflict, "None"), nil, Outcome{}, ErrContention},
		{"no reason", cancelWith("None"), nil, Outcome{}, ErrContention},
		{"other error", errors.New("boom"), nil, Outcome{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := &fakeDynamo{txErr: c.txErr, stored: c.stored}
			out, err := NewDynamoBudgets(db, "t").Reserve(context.Background(), sampleReservation())
			if out != c.want || (c.err != nil && !errors.Is(err, c.err)) || (c.name == "other error" && err == nil) {
				t.Fatalf("out %+v, err %v", out, err)
			}
		})
	}
	r := sampleReservation()
	r.Day = "today"
	if _, err := NewDynamoBudgets(&fakeDynamo{}, "t").Reserve(context.Background(), r); err == nil {
		t.Fatal("a bad day must fail")
	}
}

func TestDeferPutsOnce(t *testing.T) {
	db := &fakeDynamo{}
	b := NewDynamoBudgets(db, "t")
	if out, err := b.Defer(context.Background(), sampleReservation().Action); err != nil || !out.OK || db.puts != 1 {
		t.Fatalf("out %+v, err %v", out, err)
	}
	db.putErr, db.stored = &types.ConditionalCheckFailedException{}, storedAction("allowed")
	if out, err := b.Defer(context.Background(), sampleReservation().Action); err != nil || out != (Outcome{Exists: true, Status: "allowed"}) {
		t.Fatalf("out %+v, err %v", out, err)
	}
	db.getErr = errors.New("boom")
	if _, err := b.Defer(context.Background(), sampleReservation().Action); err == nil {
		t.Fatal("a failed read must fail")
	}
	db.putErr = errors.New("boom")
	if _, err := b.Defer(context.Background(), sampleReservation().Action); err == nil {
		t.Fatal("a failed put must fail")
	}
}

func TestPreemptReleasesTheBudgetAndDefersTheAsk(t *testing.T) {
	f := &fakeDynamo{}
	d := NewDynamoBudgets(f, "state")
	keys := []BudgetKey{{PK: "BUDGET#shared#person:p1", Cap: 1}}
	a := store.Action{RunID: "r1", ActionID: "a1"}
	moved, err := d.Preempt(context.Background(), "2026-12-01", keys, a)
	if err != nil || !moved || len(f.transact.TransactItems) != 2 {
		t.Fatalf("moved %v err %v", moved, err)
	}
	if got := *f.transact.TransactItems[1].Update.ConditionExpression; got != "#s = :from" {
		t.Fatalf("condition = %s", got)
	}
	f.txErr = cancelWith("ConditionalCheckFailed", "None")
	if moved, err := d.Preempt(context.Background(), "2026-12-01", keys, a); err != nil || moved {
		t.Fatalf("cancelled: moved %v err %v", moved, err)
	}
	f.txErr = errors.New("boom")
	if _, err := d.Preempt(context.Background(), "2026-12-01", keys, a); err == nil {
		t.Fatal("want an error")
	}
}
