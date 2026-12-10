package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"pgregory.net/rapid"
)

type tableDynamo struct {
	fakeDynamo
	mu    sync.Mutex
	items map[[2]string]map[string]types.AttributeValue
}

func newTableDynamo() *tableDynamo {
	return &tableDynamo{items: map[[2]string]map[string]types.AttributeValue{}}
}

func keyOf(item map[string]types.AttributeValue) [2]string {
	return [2]string{readS(item, "pk"), readS(item, "sk")}
}

func (f *tableDynamo) passes(p *types.Put) bool {
	old, exists := f.items[keyOf(p.Item)]
	switch aws.ToString(p.ConditionExpression) {
	case "attribute_not_exists(sk)":
		return !exists
	case "runId = :holder":
		return exists && readS(old, "runId") == readS(p.ExpressionAttributeValues, ":holder")
	}
	return true
}

func (f *tableDynamo) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reasons := make([]types.CancellationReason, len(in.TransactItems))
	failed := false
	for i, it := range in.TransactItems {
		reasons[i].Code = aws.String("None")
		if !f.passes(it.Put) {
			reasons[i].Code, failed = aws.String(conditionFailed), true
		}
	}
	if failed {
		return nil, &types.TransactionCanceledException{CancellationReasons: reasons}
	}
	for _, it := range in.TransactItems {
		f.items[keyOf(it.Put.Item)] = it.Put.Item
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

func (f *tableDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &dynamodb.GetItemOutput{Item: f.items[keyOf(in.Key)]}, nil
}

func (f *tableDynamo) setStatus(r Run, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	item := f.items[[2]string{ProgramKey(r.ProgramID), RunKey(r.RunID)}]
	item["status"] = &types.AttributeValueMemberS{Value: status}
}

func TestClaimRunRefusesASecondActiveRun(t *testing.T) {
	db := newTableDynamo()
	runs := NewRuns(db, "t")
	first, second := sampleRun(), sampleRun()
	second.RunID = "01JF3Q8M6Y4K2T9W0B5N7C1D2F"
	if err := runs.ClaimRun(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	var active *ActiveRunError
	if err := runs.ClaimRun(context.Background(), second); !errors.As(err, &active) || active.RunID != first.RunID {
		t.Fatalf("err = %v, want the first run named", err)
	}
	db.setStatus(first, "succeeded")
	if err := runs.ClaimRun(context.Background(), second); err != nil {
		t.Fatalf("a finished run should free the lock: %v", err)
	}
	other := sampleRun()
	other.RunID, other.RunDay = "01JF3Q8M6Y4K2T9W0B5N7C1D2G", "2026-12-10"
	if err := runs.ClaimRun(context.Background(), other); err != nil {
		t.Fatalf("another day has its own lock: %v", err)
	}
}

func TestClaimRunLetsOnlyOneOfManyConcurrentStartsWin(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		db := newTableDynamo()
		runs := NewRuns(db, "t")
		n := rapid.IntRange(2, 12).Draw(t, "starts")
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := sampleRun()
				r.RunID = r.RunID[:24] + string(rune('A'+i/10)) + string(rune('0'+i%10))
				errs[i] = runs.ClaimRun(context.Background(), r)
			}()
		}
		wg.Wait()
		won := 0
		for _, err := range errs {
			if err == nil {
				won++
			} else if !errors.Is(err, ErrRunActive) {
				t.Fatalf("unexpected error %v", err)
			}
		}
		if won != 1 {
			t.Fatalf("%d of %d concurrent starts won, want 1", won, n)
		}
	})
}

func TestClaimRunErrors(t *testing.T) {
	ctx := context.Background()
	exists := &types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{{Code: aws.String("None")}, {Code: aws.String(conditionFailed)}}}
	other := &types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{{Code: aws.String("ThrottlingError")}}}
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"run id taken", exists, ErrRunExists},
		{"throttled", other, other},
		{"plain error", errBoom, errBoom},
	}
	for _, c := range cases {
		if err := NewRuns(&fakeDynamo{txErr: c.err}, "t").ClaimRun(ctx, sampleRun()); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	lockFails := &types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{{Code: aws.String(conditionFailed)}, {Code: aws.String("None")}}}
	if err := NewRuns(&fakeDynamo{txErr: lockFails, err: errBoom}, "t").ClaimRun(ctx, sampleRun()); !errors.Is(err, errBoom) {
		t.Fatalf("lock read: %v", err)
	}
	if err := NewRuns(&fakeDynamo{txErr: lockFails}, "t").ClaimRun(ctx, sampleRun()); !errors.Is(err, ErrRunActive) {
		t.Fatalf("a lock that never frees: %v", err)
	}
}

func TestLockKeyAndIsActive(t *testing.T) {
	if got := LockKey(sampleRun()); got != "ACTIVE#dry_run#000003#2026-12-09" {
		t.Fatalf("lock key = %s", got)
	}
	for status, want := range map[string]bool{"running": true, "awaiting_approval": true, "succeeded": false, "failed": false, "rejected": false} {
		if IsActive(status) != want {
			t.Errorf("IsActive(%s) != %v", status, want)
		}
	}
}

func TestFindApprovalReadsEveryPage(t *testing.T) {
	approved := sampleRun()
	approved.Mode, approved.ApprovedBy, approved.ApprovedAt = ModeLive, "user-sub", started
	fake := &pagedDynamo{pages: [][]map[string]types.AttributeValue{{}, {encodeRun(t, approved)}}}
	got, ok, err := NewRuns(fake, "t").FindApproval(context.Background(), "catalog-fill", 3)
	if err != nil || !ok || got.ApprovedBy != "user-sub" || len(fake.queries) != 2 {
		t.Fatalf("ok %v err %v queries %d", ok, err, len(fake.queries))
	}
	if got := aws.ToString(fake.queries[0].FilterExpression); got != "#m = :live AND programVersion = :v AND attribute_exists(approvedBy)" {
		t.Fatalf("filter = %s", got)
	}
	none := &pagedDynamo{pages: [][]map[string]types.AttributeValue{{}}}
	if _, ok, err := NewRuns(none, "t").FindApproval(context.Background(), "p", 1); ok || err != nil {
		t.Fatalf("ok %v err %v", ok, err)
	}
	if _, _, err := NewRuns(&pagedDynamo{fakeDynamo: fakeDynamo{err: errBoom}}, "t").FindApproval(context.Background(), "p", 1); !errors.Is(err, errBoom) {
		t.Fatalf("err %v", err)
	}
}

func TestRejectRunEndsTheRunUnderACondition(t *testing.T) {
	waiting := sampleRun()
	waiting.Mode, waiting.Status = ModeLive, StatusAwaitingApproval
	rejected := waiting
	rejected.Status, rejected.FinishedAt = StatusRejected, started.Add(time.Hour)
	fake := &fakeDynamo{items: []map[string]types.AttributeValue{encodeRun(t, waiting)}, updateOut: encodeRun(t, rejected)}
	got, err := NewRuns(fake, "t").RejectRun(context.Background(), waiting.RunID, "user-sub", "person", started.Add(time.Hour))
	if err != nil || got.Status != StatusRejected {
		t.Fatalf("run %+v, err %v", got, err)
	}
	if aws.ToString(fake.update.UpdateExpression) != "SET #s = :to, rejectedBy = :by, rejectedVia = :via, finishedAt = :at" || readS(fake.update.ExpressionAttributeValues, ":to") != StatusRejected {
		t.Fatalf("update = %+v", fake.update)
	}
}

func TestApproveRunSetsTheApproverUnderACondition(t *testing.T) {
	waiting := sampleRun()
	waiting.Mode, waiting.Status = ModeLive, StatusAwaitingApproval
	approved := waiting
	approved.Status, approved.ApprovedBy, approved.ApprovedAt = StatusRunning, "user-sub", started.Add(time.Hour)
	fake := &fakeDynamo{items: []map[string]types.AttributeValue{encodeRun(t, waiting)}, updateOut: encodeRun(t, approved)}
	got, err := NewRuns(fake, "t").ApproveRun(context.Background(), waiting.RunID, "user-sub", "token:tk_1", started.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.ApprovedBy != "user-sub" || !got.ApprovedAt.Equal(started.Add(time.Hour)) || got.Status != StatusRunning {
		t.Fatalf("run = %+v", got)
	}
	if aws.ToString(fake.update.ConditionExpression) != "#s = :waiting" || readS(fake.update.ExpressionAttributeValues, ":at") != "2026-12-09T11:00:00Z" ||
		readS(fake.update.ExpressionAttributeValues, ":via") != "token:tk_1" {
		t.Fatalf("update = %+v", fake.update)
	}
	fake.updateErr = &types.ConditionalCheckFailedException{}
	if _, err := NewRuns(fake, "t").ApproveRun(context.Background(), waiting.RunID, "u", "person", started); !errors.Is(err, ErrNotAwaitingApproval) {
		t.Fatalf("err = %v", err)
	}
	fake.updateErr = errBoom
	if _, err := NewRuns(fake, "t").ApproveRun(context.Background(), waiting.RunID, "u", "person", started); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewRuns(&fakeDynamo{}, "t").ApproveRun(context.Background(), "x", "u", "person", started); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("err = %v", err)
	}
	bad := encodeRun(t, waiting)
	bad["approvedAt"] = &types.AttributeValueMemberS{Value: "later"}
	if _, err := NewRuns(&fakeDynamo{items: []map[string]types.AttributeValue{bad}}, "t").GetRun(context.Background(), "x"); err == nil {
		t.Fatal("a bad approvedAt decoded")
	}
}
