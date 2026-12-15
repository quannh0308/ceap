package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/audit"
)

type auditTable struct {
	indexTable
	puts    []*dynamodb.PutItemInput
	queries []*dynamodb.QueryInput
}

func (m *auditTable) PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	m.puts = append(m.puts, in)
	if _, ok := m.items[readKey(in.Item)]; ok && in.ConditionExpression != nil {
		return nil, &types.ConditionalCheckFailedException{}
	}
	return m.indexTable.PutItem(ctx, in, opts...)
}

func (m *auditTable) Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	m.queries = append(m.queries, in)
	out, err := m.indexTable.Query(ctx, in, opts...)
	if err == nil && len(out.Items) > 0 {
		out.LastEvaluatedKey = map[string]types.AttributeValue{"sk": out.Items[len(out.Items)-1]["sk"]}
	}
	return out, err
}

func TestAuditWritesOnceUnderTheTrailKey(t *testing.T) {
	table := &auditTable{indexTable: *newIndexTable()}
	a := NewAudit(table, "t", "dev")
	err := a.WriteAuditEntry(context.Background(), AuditEntry{ID: "x1", Actor: "sub-1", Action: "install", Target: "app:catalog-fill", At: enableTime})
	if err != nil {
		t.Fatal(err)
	}
	item := table.items["AUDIT#dev|T#2026-12-11T08:00:00.000000000Z#x1"]
	if readS(item, "unit") != audit.RootUnit || !strings.Contains(readS(item, "body"), `"verb":"install"`) {
		t.Fatalf("items %v", table.items)
	}
	if *table.puts[0].ConditionExpression != "attribute_not_exists(pk)" {
		t.Fatal("audit writes must be conditional")
	}
	err = a.WriteAuditEntry(context.Background(), AuditEntry{ID: "x1", Actor: "sub-1", Action: "install", Target: "app:catalog-fill", At: enableTime})
	if !errors.Is(err, audit.ErrExists) {
		t.Fatalf("second write: %v", err)
	}
	table.err = errors.New("boom")
	if err := a.WriteAuditEntry(context.Background(), AuditEntry{ID: "x2", At: enableTime}); err == nil || errors.Is(err, audit.ErrExists) {
		t.Fatalf("want write error, got %v", err)
	}
}

func TestAuditListsNewestFirstFromTheCursor(t *testing.T) {
	table := &auditTable{indexTable: *newIndexTable()}
	a := NewAudit(table, "t", "dev")
	tr := a.Trail(func() time.Time { return enableTime })
	if _, err := tr.Record(context.Background(), audit.Entry{ID: "a", Verb: "accept", Actor: "agent"}); err != nil {
		t.Fatal(err)
	}
	got, last, err := tr.List(context.Background(), "T#2026-12-12", 10)
	if err != nil || len(got) != 1 || got[0].Verb != "accept" || last == "" {
		t.Fatalf("got %v last %q err %v", got, last, err)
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

func TestActorKind(t *testing.T) {
	if actorKind("agent") != audit.ActorAgent || actorKind("ceap") != audit.ActorCEAP || actorKind("sub") != audit.ActorPerson {
		t.Fatal("actor kinds")
	}
}
