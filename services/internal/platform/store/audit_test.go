package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

type auditTable struct {
	items   map[string]map[string]types.AttributeValue
	txs     []*dynamodb.TransactWriteItemsInput
	puts    []*dynamodb.PutItemInput
	queries []*dynamodb.QueryInput
	updates int
	err     error
}

func newAuditTable() *auditTable {
	return &auditTable{items: map[string]map[string]types.AttributeValue{}}
}

func (m *auditTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	m.puts = append(m.puts, in)
	if m.err != nil {
		return nil, m.err
	}
	if _, ok := m.items[readKey(in.Item)]; ok && in.ConditionExpression != nil {
		return nil, &types.ConditionalCheckFailedException{}
	}
	m.items[readKey(in.Item)] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (m *auditTable) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	m.txs = append(m.txs, in)
	if m.err != nil {
		return nil, m.err
	}
	reasons, failed := []types.CancellationReason{}, false
	for _, it := range in.TransactItems {
		code := "None"
		if _, ok := m.items[readKey(it.Put.Item)]; ok {
			code, failed = "ConditionalCheckFailed", true
		}
		reasons = append(reasons, types.CancellationReason{Code: &code})
	}
	if failed {
		return nil, &types.TransactionCanceledException{CancellationReasons: reasons}
	}
	for _, it := range in.TransactItems {
		m.items[readKey(it.Put.Item)] = it.Put.Item
	}
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

func (m *auditTable) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: m.items[readKey(in.Key)]}, nil
}

func (m *auditTable) UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	m.updates++
	return &dynamodb.UpdateItemOutput{}, nil
}

func (m *auditTable) BatchGetItem(_ context.Context, in *dynamodb.BatchGetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	out := map[string][]map[string]types.AttributeValue{}
	for name, ka := range in.RequestItems {
		for _, k := range ka.Keys {
			if it, ok := m.items[readKey(k)]; ok {
				out[name] = append(out[name], it)
			}
		}
	}
	return &dynamodb.BatchGetItemOutput{Responses: out}, nil
}

func (m *auditTable) keysOf(pk, before string, forward bool) []string {
	sks := []string{}
	for _, it := range m.items {
		sk := readS(it, "sk")
		if readS(it, "pk") == pk && strings.HasPrefix(sk, audit.SortPrefix) && (before == "" || sk < before) {
			sks = append(sks, sk)
		}
	}
	sort.Strings(sks)
	if !forward {
		sort.Sort(sort.Reverse(sort.StringSlice(sks)))
	}
	return sks
}

func (m *auditTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	m.queries = append(m.queries, in)
	if m.err != nil {
		return nil, m.err
	}
	pk, before := readS(in.ExpressionAttributeValues, ":pk"), readS(in.ExpressionAttributeValues, ":before")
	if in.ExclusiveStartKey != nil {
		before = readS(in.ExclusiveStartKey, "sk")
	}
	out := &dynamodb.QueryOutput{}
	for _, sk := range m.keysOf(pk, before, in.ScanIndexForward == nil || *in.ScanIndexForward) {
		if in.Limit != nil && len(out.Items) == int(*in.Limit) {
			out.LastEvaluatedKey = map[string]types.AttributeValue{"pk": attrS(pk), "sk": out.Items[len(out.Items)-1]["sk"]}
			break
		}
		out.Items = append(out.Items, m.items[pk+"|"+sk])
	}
	return out, nil
}

func TestAuditWritesTheEntryAndItsIndexItemInOneTransaction(t *testing.T) {
	table := newAuditTable()
	table.items["UNIT#u_care|META"] = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "UNIT#u_care"}, "sk": &types.AttributeValueMemberS{Value: "META"},
		"path": &types.AttributeValueMemberS{Value: "/u_root/u_retail/u_care"}}
	tr := NewAudit(table, "t", "dev").Trail(func() time.Time { return enableTime })
	e, err := tr.Record(context.Background(), audit.Entry{ID: "x1", Verb: "accept", Actor: "sub-1", Unit: "u_care"})
	if err != nil {
		t.Fatal(err)
	}
	if len(table.txs) != 1 || len(table.txs[0].TransactItems) != 2 || len(table.puts) != 0 {
		t.Fatalf("want one transaction of two puts, got %d transactions and %d puts", len(table.txs), len(table.puts))
	}
	for _, it := range table.txs[0].TransactItems {
		if it.Put == nil || *it.Put.ConditionExpression != "attribute_not_exists(pk)" {
			t.Fatalf("every write must be a conditional put: %+v", it)
		}
	}
	sk := audit.SortKey(e.At, e.ID)
	entry, index := table.items["AUDIT#dev|"+sk], table.items["AUDITIDX#u_care|"+sk]
	if readS(entry, "unit") != "u_care" || !strings.Contains(readS(entry, "body"), `"verb":"accept"`) {
		t.Fatalf("entry %v", entry)
	}
	if readS(index, "ref") != "AUDIT#dev" || readS(index, "path") != "/u_root/u_retail/u_care" || readS(index, "body") != "" {
		t.Fatalf("index item %v", index)
	}
	if _, err := tr.Record(context.Background(), audit.Entry{ID: "x1", At: e.At, Verb: "accept", Unit: "u_care"}); !errors.Is(err, audit.ErrExists) {
		t.Fatalf("second write: %v", err)
	}
	table.err = errors.New("boom")
	if _, err := tr.Record(context.Background(), audit.Entry{ID: "x2", Verb: "accept"}); err == nil || errors.Is(err, audit.ErrExists) {
		t.Fatalf("want write error, got %v", err)
	}
}

func TestAuditIndexOfAUnitWithNoUnitItemNamesTheUnitAlone(t *testing.T) {
	table := newAuditTable()
	tr := NewAudit(table, "t", "dev").Trail(func() time.Time { return enableTime })
	e, err := tr.Record(context.Background(), audit.Entry{ID: "x1", Verb: "install"})
	if err != nil {
		t.Fatal(err)
	}
	if got := readS(table.items["AUDITIDX#u_root|"+audit.SortKey(e.At, e.ID)], "path"); got != "/u_root" {
		t.Fatalf("path %q", got)
	}
}

func TestAuditListsNewestFirstFromTheCursor(t *testing.T) {
	table := newAuditTable()
	a := NewAudit(table, "t", "dev")
	tr := a.Trail(func() time.Time { return enableTime })
	if _, err := tr.Record(context.Background(), audit.Entry{ID: "a", Verb: "accept", Actor: "agent"}); err != nil {
		t.Fatal(err)
	}
	got, _, err := tr.List(context.Background(), "T#2026-12-12", 10)
	if err != nil || len(got) != 1 || got[0].Verb != "accept" {
		t.Fatalf("got %v err %v", got, err)
	}
	q := table.queries[0]
	if *q.ScanIndexForward || readS(q.ExclusiveStartKey, "sk") != "T#2026-12-12" || readS(q.ExpressionAttributeValues, ":t") != "T#" {
		t.Fatalf("query %+v", q)
	}
	table.err = errors.New("boom")
	if _, _, err := tr.List(context.Background(), "", 10); err == nil {
		t.Fatal("want list error")
	}
}

func recordAt(t *testing.T, tr audit.Trail, id, unit string, minute int) {
	t.Helper()
	at := enableTime.Add(time.Duration(minute) * time.Minute)
	if _, err := tr.Record(context.Background(), audit.Entry{ID: id, At: at, Verb: id, Unit: unit}); err != nil {
		t.Fatal(err)
	}
}

func TestAuditListsTheEntriesOfSomeUnitsMergedByTime(t *testing.T) {
	table := newAuditTable()
	tr := NewAudit(table, "t", "dev").Trail(func() time.Time { return enableTime })
	recordAt(t, tr, "care1", "u_care", 1)
	recordAt(t, tr, "orders1", "u_orders", 2)
	recordAt(t, tr, "fraud1", "u_fraud", 3)
	recordAt(t, tr, "care2", "u_care", 4)
	recordAt(t, tr, "root1", "u_root", 5)
	got, last, err := tr.ListUnits(context.Background(), []string{"u_care", "u_orders"}, "", 2)
	if err != nil || len(got) != 2 || got[0].Verb != "care2" || got[1].Verb != "orders1" || last == "" {
		t.Fatalf("first page %v last %q err %v", got, last, err)
	}
	got, last, err = tr.ListUnits(context.Background(), []string{"u_care", "u_orders"}, last, 2)
	if err != nil || len(got) != 1 || got[0].Verb != "care1" || last != "" {
		t.Fatalf("second page %v last %q err %v", got, last, err)
	}
	if _, _, err := tr.ListUnits(context.Background(), []string{"u_care"}, "x", 2); !errors.Is(err, audit.ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func seedOldEntries(table *auditTable) map[string]string {
	for i, unit := range []string{"u_root", "u_care", ""} {
		sk := audit.SortKey(enableTime.Add(time.Duration(i)*time.Minute), "old"+string(rune('a'+i)))
		table.items["AUDIT#dev|"+sk] = map[string]types.AttributeValue{"pk": attrS("AUDIT#dev"), "sk": attrS(sk), "body": attrS(`{"verb":"old"}`), "unit": attrS(unit)}
	}
	before := map[string]string{}
	for k, it := range table.items {
		before[k] = readS(it, "body") + readS(it, "unit")
	}
	return before
}

func countPrefix(items map[string]map[string]types.AttributeValue, prefix string) int {
	n := 0
	for k := range items {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func TestAuditBackfillWritesAnIndexItemPerOldEntryAndChangesNoEntry(t *testing.T) {
	table := newAuditTable()
	before := seedOldEntries(table)
	a := NewAudit(table, "t", "dev")
	written, skipped, err := a.BackfillIndex(context.Background())
	if err != nil || written != 3 || skipped != 0 || len(table.items) != 6 {
		t.Fatalf("first run wrote %d skipped %d err %v, %d items", written, skipped, err, len(table.items))
	}
	for k, was := range before {
		if readS(table.items[k], "body")+readS(table.items[k], "unit") != was {
			t.Fatalf("backfill changed %s", k)
		}
	}
	for _, p := range table.puts {
		if !strings.HasPrefix(readS(p.Item, "pk"), "AUDITIDX#") || *p.ConditionExpression != "attribute_not_exists(pk)" {
			t.Fatalf("backfill may only add index items: %v", p.Item)
		}
	}
	if table.updates != 0 || len(table.txs) != 0 {
		t.Fatal("backfill must not update or rewrite an entry")
	}
	if n := countPrefix(table.items, "AUDITIDX#u_root|"); n != 2 {
		t.Fatalf("an entry with no unit is indexed under the root unit: %d", n)
	}
	written, skipped, err = a.BackfillIndex(context.Background())
	if err != nil || written != 0 || skipped != 3 {
		t.Fatalf("second run wrote %d skipped %d err %v", written, skipped, err)
	}
}

func TestActorKind(t *testing.T) {
	if actorKind("agent") != audit.ActorAgent || actorKind("ceap") != audit.ActorCEAP || actorKind("sub") != audit.ActorPerson {
		t.Fatal("actor kinds")
	}
}
