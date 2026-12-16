package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

type conditionalDynamo struct {
	fakeDynamo
	keys map[[2]string]bool
	puts int
}

func (f *conditionalDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.puts++
	if f.putError != nil {
		return nil, f.putError
	}
	k := keyOf(in.Item)
	if f.keys[k] && aws.ToString(in.ConditionExpression) == "attribute_not_exists(sk)" {
		return nil, &types.ConditionalCheckFailedException{}
	}
	f.keys[k] = true
	f.put = in
	return &dynamodb.PutItemOutput{}, nil
}

func sampleAction(id string) Action {
	return Action{
		RunID: sampleRun().RunID, ActionID: id, ProgramID: "catalog-fill", ProgramVersion: 3, GapID: "g" + id, Subject: "22142",
		Field: "description", Kind: "auto_fill", Status: StatusExecuted, Value: "ZINC LACE BOX", Confidence: 0.9231,
		Source: "lookup_same_key:12 rows", ApprovedBy: "user-sub", ExecutedAt: started,
	}
}

func TestPutActionsWritesEachIDOnce(t *testing.T) {
	db := &conditionalDynamo{keys: map[[2]string]bool{}}
	actions := NewActions(db, "t")
	n, err := actions.PutActions(context.Background(), []Action{sampleAction("a1"), sampleAction("a2")})
	if err != nil || n != 2 {
		t.Fatalf("written %d, err %v", n, err)
	}
	if readS(db.put.Item, "pk") != "RUN#"+sampleRun().RunID || readS(db.put.Item, "sk") != "ACTION#a2" || readS(db.put.Item, "executedAt") != "2026-12-09T10:00:00Z" {
		t.Fatalf("item %v", db.put.Item)
	}
	n, err = actions.PutActions(context.Background(), []Action{sampleAction("a1"), sampleAction("a3")})
	if err != nil || n != 1 || len(db.keys) != 3 {
		t.Fatalf("a retry wrote %d new items, err %v, %d stored", n, err, len(db.keys))
	}
	db.putError = errBoom
	if _, err := actions.PutActions(context.Background(), []Action{sampleAction("a4")}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestActionSurvivesARoundTrip(t *testing.T) {
	a := sampleAction("a1")
	a.Kind, a.Status, a.PersonKey, a.Reason, a.Channel, a.Attempts = "ask", StatusDeferred, "p1", "BUDGET#shared#person:p1", "email", 2
	a.PSuccess, a.Cost, a.EV = 0.2, 0.1, 0.1
	a.Considered = []chooser.Option{{Kind: "ask", PSuccess: 0.2, Cost: 0.1, EV: 0.1, Available: true}}
	av, err := MarshalAction(&a)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalAction(av)
	if diff := cmp.Diff(a, got); err != nil || diff != "" {
		t.Fatalf("err %v, round trip (-want +got):\n%s", err, diff)
	}
	a.ExecutedAt = time.Time{}
	av, _ = MarshalAction(&a)
	if _, ok := av["executedAt"]; ok {
		t.Fatal("a zero executedAt must be left out")
	}
	av["executedAt"] = &types.AttributeValueMemberS{Value: "yesterday"}
	if _, err := UnmarshalAction(av); err == nil {
		t.Fatal("a bad executedAt must fail")
	}
	if _, err := UnmarshalAction(map[string]types.AttributeValue{"attempts": &types.AttributeValueMemberS{Value: "x"}}); err == nil {
		t.Fatal("a bad item must fail")
	}
}

type actionDynamo struct {
	fakeDynamo
	pages   [][]map[string]types.AttributeValue
	updated *dynamodb.UpdateItemInput
}

func (f *actionDynamo) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	page := 0
	if in.ExclusiveStartKey != nil {
		page = 1
	}
	out := &dynamodb.QueryOutput{Items: f.pages[page]}
	if page+1 < len(f.pages) {
		out.LastEvaluatedKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "x"}}
	}
	return out, nil
}

func (f *actionDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.updated = in
	return &dynamodb.UpdateItemOutput{}, f.updateErr
}

func TestListRunActionsSkipsResultsAndPages(t *testing.T) {
	a1, a2 := sampleAction("a1"), sampleAction("a2")
	i1, _ := MarshalAction(&a1)
	i2, _ := MarshalAction(&a2)
	result := map[string]types.AttributeValue{"pk": i1["pk"], "sk": &types.AttributeValueMemberS{Value: "ACTION#a1#RESULT"}}
	db := &actionDynamo{pages: [][]map[string]types.AttributeValue{{i1, result}, {i2}}}
	got, err := NewActions(db, "t").ListRunActions(context.Background(), a1.RunID)
	if err != nil || len(got) != 2 || got[1].ActionID != "a2" || got[0].RunID != a1.RunID {
		t.Fatalf("actions %+v, err %v", got, err)
	}
	db.pages = [][]map[string]types.AttributeValue{{{"attempts": &types.AttributeValueMemberS{Value: "x"}}}}
	if _, err := NewActions(db, "t").ListRunActions(context.Background(), "r"); err == nil {
		t.Fatal("a bad item must fail")
	}
	db.err = errBoom
	if _, err := NewActions(db, "t").ListRunActions(context.Background(), "r"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestMoveActionIsConditional(t *testing.T) {
	db := &actionDynamo{}
	a := sampleAction("a1")
	a.Status, a.Attempts, a.Reason = StatusFailed, 4, "status 500"
	moved, err := NewActions(db, "t").MoveAction(context.Background(), &a, StatusSending)
	if err != nil || !moved || aws.ToString(db.updated.ConditionExpression) != "#s = :from" {
		t.Fatalf("moved %v, err %v", moved, err)
	}
	if aws.ToString(db.updated.UpdateExpression) != "SET #s = :to, attempts = :n, executedAt = :at, reason = :r" {
		t.Fatalf("update %s", aws.ToString(db.updated.UpdateExpression))
	}
	db.updateErr = &types.ConditionalCheckFailedException{}
	if moved, err := NewActions(db, "t").MoveAction(context.Background(), &a, StatusSending); err != nil || moved {
		t.Fatalf("moved %v, err %v", moved, err)
	}
	db.updateErr = errBoom
	if _, err := NewActions(db, "t").MoveAction(context.Background(), &a, StatusSending); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestGetAction(t *testing.T) {
	a := sampleAction("a1")
	item, _ := MarshalAction(&a)
	got, err := NewActions(&fakeDynamo{item: item}, "t").GetAction(context.Background(), a.RunID, "a1")
	if err != nil || got.ActionID != "a1" {
		t.Fatalf("action %+v, err %v", got, err)
	}
	if _, err := NewActions(&fakeDynamo{}, "t").GetAction(context.Background(), a.RunID, "a1"); !errors.Is(err, ErrActionNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewActions(&fakeDynamo{err: errBoom}, "t").GetAction(context.Background(), a.RunID, "a1"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func receipt(sk, status string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"sk": &types.AttributeValueMemberS{Value: sk}, "kind": &types.AttributeValueMemberS{Value: "receipt"}, "answer": &types.AttributeValueMemberS{Value: status},
	}
}

func TestCountRunActionsCountsStatusesAndAnswers(t *testing.T) {
	item := func(sk, status string) map[string]types.AttributeValue {
		return map[string]types.AttributeValue{"sk": &types.AttributeValueMemberS{Value: sk}, "status": &types.AttributeValueMemberS{Value: status}}
	}
	db := &actionDynamo{pages: [][]map[string]types.AttributeValue{
		{item("ACTION#a", StatusAllowed), item("ACTION#b", StatusSending), item("ACTION#c", StatusDeferred)},
		{item("ACTION#d", StatusExecuted), item("ACTION#d#RESULT", ""), item("ACTION#e", StatusFailed), {"x": &types.AttributeValueMemberS{Value: "y"}},
			receipt("ACTION#f#RESULT", "sent"), receipt("ACTION#g#RESULT", "sent"), receipt("ACTION#h#RESULT", "skipped"), receipt("ACTION#i#RESULT", "failed"), receipt("ACTION#j#RESULT", "delivered")},
	}}
	got, err := NewActions(db, "t").CountRunActions(context.Background(), "r")
	want := ActionCounts{Allowed: 2, Deferred: 1, Executed: 1, Failed: 1, Answered: 6, Receipts: ReceiptCounts{Sent: 2, Skipped: 1, Failed: 1}}
	if err != nil || got != want {
		t.Fatalf("counts %+v, err %v", got, err)
	}
	db.err = errBoom
	if _, err := NewActions(db, "t").CountRunActions(context.Background(), "r"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

type keyedDynamo struct {
	fakeDynamo
	byID map[string]map[string]types.AttributeValue
}

func (f *keyedDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	sk, _ := in.Key["sk"].(*types.AttributeValueMemberS)
	return &dynamodb.GetItemOutput{Item: f.byID[sk.Value]}, f.err
}

func TestListRunActionsReadsOnlyTheBatchIDs(t *testing.T) {
	a1, a2 := sampleAction("a1"), sampleAction("a2")
	i1, _ := MarshalAction(&a1)
	i2, _ := MarshalAction(&a2)
	db := &keyedDynamo{byID: map[string]map[string]types.AttributeValue{"ACTION#a1": i1, "ACTION#a2": i2}}
	ctx := WithActionIDs(context.Background(), []string{"a2", "gone"})
	got, err := NewActions(db, "t").ListRunActions(ctx, a1.RunID)
	if err != nil || len(got) != 1 || got[0].ActionID != "a2" {
		t.Fatalf("actions %+v, err %v", got, err)
	}
	db.err = errBoom
	if _, err := NewActions(db, "t").ListRunActions(ctx, a1.RunID); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}
