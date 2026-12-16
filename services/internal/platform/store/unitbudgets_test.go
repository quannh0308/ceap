package store

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

type budgetTable struct{ *table }

func numberOf(item map[string]types.AttributeValue, name string) int64 {
	n, _ := strconv.ParseInt(textOf(item, name), 10, 64)
	return n
}

func (b budgetTable) fails(u *types.Update) bool {
	old := b.items[tableKey(u.Key)]
	cond := aws.ToString(u.ConditionExpression)
	switch {
	case strings.Contains(cond, "used <= :max"):
		return old != nil && numberOf(old, "used") > numberOf(u.ExpressionAttributeValues, ":max")
	case cond == "attribute_exists(gsi1pk)":
		return old == nil || textOf(old, "gsi1pk") == ""
	}
	return false
}

func (b budgetTable) apply(u *types.Update) {
	k := tableKey(u.Key)
	item := b.items[k]
	if item == nil {
		item = map[string]types.AttributeValue{"pk": u.Key["pk"], "sk": u.Key["sk"]}
	}
	if strings.HasPrefix(aws.ToString(u.UpdateExpression), "ADD") {
		for attr, v := range map[string]string{"spent": ":s", "reserved": ":r", "used": ":u"} {
			item[attr] = number(numberOf(item, attr) + numberOf(u.ExpressionAttributeValues, v))
		}
	} else {
		item["spent"] = u.ExpressionAttributeValues[":s"]
		delete(item, "gsi1pk")
	}
	b.items[k] = item
}

func (b budgetTable) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	reasons := make([]types.CancellationReason, len(in.TransactItems))
	failed := false
	for i, w := range in.TransactItems {
		if w.Update != nil && b.fails(w.Update) || w.Put != nil && b.items[tableKey(w.Put.Item)] != nil {
			reasons[i].Code, failed = aws.String("ConditionalCheckFailed"), true
		}
	}
	if failed {
		return nil, &types.TransactionCanceledException{CancellationReasons: reasons}
	}
	for _, w := range in.TransactItems {
		if w.Update != nil {
			b.apply(w.Update)
		} else {
			b.items[tableKey(w.Put.Item)] = w.Put.Item
		}
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

func (b budgetTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	out := []map[string]types.AttributeValue{}
	for _, it := range b.items {
		if textOf(it, "gsi1pk") == textOf(in.ExpressionAttributeValues, ":pk") {
			out = append(out, it)
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

func TestReserveSettleAndReleaseOnTheUnitPath(t *testing.T) {
	ctx := context.Background()
	s := NewOrgs(budgetTable{newTable()}, "t")
	until := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r := org.Reservation{ID: "r1", Kind: org.KindGlue, Month: "2026-12", Units: []string{"u_root", "u_retail"}, Limits: map[string]float64{"u_retail": 1}, Amount: 0.8, Until: until}
	if over, err := s.Reserve(ctx, r); err != nil || over != "" {
		t.Fatalf("first: %q %v", over, err)
	}
	r.ID = "r2"
	if over, err := s.Reserve(ctx, r); err != nil || over != "u_retail" {
		t.Fatalf("second must stop at Retail: %q %v", over, err)
	}
	open, err := s.ListReservations(ctx)
	if err != nil || len(open) != 1 || open[0].ID != "r1" || open[0].Amount != 0.8 {
		t.Fatalf("open: %+v %v", open, err)
	}
	if err := s.Settle(ctx, "r1", 0.25); err != nil {
		t.Fatal(err)
	}
	if err := s.Settle(ctx, "r1", 0.25); err != nil {
		t.Fatal("a second settle is a no-op")
	}
	b, err := s.ReadBudgets(ctx, []string{"u_root", "u_retail"}, org.KindGlue, "2026-12")
	if err != nil || b["u_retail"].Spent != 0.25 || b["u_retail"].Reserved != 0 || b["u_root"].Spent != 0.25 {
		t.Fatalf("budgets: %+v %v", b, err)
	}
	if open, _ := s.ListReservations(ctx); len(open) != 0 {
		t.Fatalf("closed reservations stay listed: %+v", open)
	}
	if err := s.AddSpend(ctx, []string{"u_root"}, org.KindAI, "2026-12", 0.1); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.ReadBudgets(ctx, []string{"u_root"}, org.KindAI, "2026-12"); b["u_root"].Spent != 0.1 {
		t.Fatalf("ai: %+v", b)
	}
}

func TestGrantsAndRequestsKeepTheirFieldsAndIndexes(t *testing.T) {
	ctx := context.Background()
	s := NewOrgs(budgetTable{newTable()}, "t")
	exp := time.Date(2027, 3, 16, 9, 0, 0, 0, time.UTC)
	g := org.Grant{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "use", JoinHashed: true, Expires: exp, Owner: "u_fraud"}
	if err := s.PutGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListUnitGrants(ctx, "u_orders")
	if err != nil || len(got) != 1 || got[0] != g {
		t.Fatalf("grants %+v %v", got, err)
	}
	if err := s.DeleteGrant(ctx, "dataset", "paysim", "u_orders"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGrant(ctx, "dataset", "paysim", "u_orders"); err == nil {
		t.Fatal("a missing grant must fail")
	}
	it := toOwnerItem(org.Owner{Kind: "dataset", ID: "reviews", Unit: "u_care", Steward: "tuan"})
	if it.GSI1PK != "STEWARD#tuan" || it.GSI2PK != "UNITOBJ#u_care" {
		t.Fatalf("owner item %+v", it)
	}
	req := org.InboxItem{Dataset: "reviews", Key: "T#1#n1", NeedID: "n1", What: "email", Status: "open", By: "an", At: exp}
	if err := s.PutInbox(ctx, req); err != nil {
		t.Fatal(err)
	}
	req.Status, req.AnsweredBy, req.AnsweredAt = "accepted", "mai", exp
	if err := s.UpdateInbox(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := s.PutNotice(ctx, org.Notice{Unit: "u_care", Key: "T#1", Kind: org.NoticeGrant, Text: "ends soon", At: exp}); err != nil {
		t.Fatal(err)
	}
}
