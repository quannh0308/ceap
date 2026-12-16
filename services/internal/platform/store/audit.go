package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

// AuditEntry is the short form older callers write: who did what to which target.
type AuditEntry struct {
	ID     string
	Actor  string
	Action string
	Target string
	At     time.Time
}

// AuditAPI is the DynamoDB client as the trail needs it: one transaction per entry, and batch reads through the index.
type AuditAPI interface {
	DynamoAPI
	TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
	BatchGetItem(ctx context.Context, in *dynamodb.BatchGetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error)
}

// Audit stores the trail as AUDIT#<account> / T#<time>#<id>, each item written once; it has no update or delete.
// Each entry has an index item AUDITIDX#<unit> / the same sort key, written in the same transaction.
type Audit struct {
	client AuditAPI
	table  string
	stage  string
}

func NewAudit(client AuditAPI, table, stage string) *Audit {
	return &Audit{client: client, table: table, stage: stage}
}

func AuditKey(stage string) string { return audit.Key(stage) }

func AuditSortKey(at time.Time, id string) string { return audit.SortKey(at, id) }

// Trail is the audit trail of this stage's account.
func (a *Audit) Trail(now func() time.Time) audit.Trail {
	return audit.Trail{Store: a, Account: a.stage, Now: now}
}

// WriteAuditEntry records a short entry in the trail.
func (a *Audit) WriteAuditEntry(ctx context.Context, e AuditEntry) error {
	kind, _, _ := strings.Cut(e.Target, " ")
	full := audit.Entry{ID: e.ID, At: e.At, Actor: e.Actor, ActorKind: actorKind(e.Actor), Verb: e.Action, Text: e.Action + " " + e.Target,
		Object: audit.Object{Kind: strings.TrimSuffix(kind, ":"), ID: e.Target, Label: e.Target}}
	_, err := a.Trail(func() time.Time { return e.At }).Record(ctx, full)
	return err
}

func actorKind(actor string) string {
	switch actor {
	case "agent":
		return audit.ActorAgent
	case "ceap":
		return audit.ActorCEAP
	}
	return audit.ActorPerson
}

func (a *Audit) PutEntry(ctx context.Context, pk, sk string, body []byte, unit string, at time.Time) error {
	stamp := at.UTC().Format(time.RFC3339Nano)
	entry := map[string]types.AttributeValue{
		"pk": attrS(pk), "sk": attrS(sk), "body": attrS(string(body)), "unit": attrS(unit), "at": attrS(stamp),
	}
	path, err := a.readPath(ctx, unit)
	if err != nil {
		return err
	}
	_, err = a.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: &types.Put{TableName: aws.String(a.table), Item: entry, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
		{Put: &types.Put{TableName: aws.String(a.table), Item: indexItem(pk, sk, unit, path, stamp), ConditionExpression: aws.String("attribute_not_exists(pk)")}},
	}})
	if isConditionFailed(err) {
		return audit.ErrExists
	}
	if err != nil {
		return fmt.Errorf("write audit %s: %w", sk, err)
	}
	return nil
}

func attrS(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func indexItem(ref, sk, unit, path, stamp string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": attrS(audit.IndexKey(unit)), "sk": attrS(sk), "ref": attrS(ref), "path": attrS(path), "at": attrS(stamp)}
}

func isConditionFailed(err error) bool {
	var cancel *types.TransactionCanceledException
	if !errors.As(err, &cancel) {
		return false
	}
	for _, r := range cancel.CancellationReasons {
		if aws.ToString(r.Code) == "ConditionalCheckFailed" {
			return true
		}
	}
	return false
}

// readPath reads a unit's path at the time of the entry; a stage with no unit item gives the unit alone.
func (a *Audit) readPath(ctx context.Context, unit string) (string, error) {
	out, err := a.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(a.table), Key: map[string]types.AttributeValue{"pk": attrS(UnitKey(unit)), "sk": attrS(metaSK)}})
	if err != nil {
		return "", fmt.Errorf("read the path of %s: %w", unit, err)
	}
	if p := readString(out.Item, "path"); p != "" {
		return p, nil
	}
	return "/" + unit, nil
}

func (a *Audit) ListEntries(ctx context.Context, pk, before string, limit int) (bodies [][]byte, last string, err error) {
	in := &dynamodb.QueryInput{
		TableName: aws.String(a.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :t)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: pk}, ":t": &types.AttributeValueMemberS{Value: audit.SortPrefix}},
		ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(int32(limit)),
	}
	if before != "" {
		in.ExclusiveStartKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: before}}
	}
	out, err := a.client.Query(ctx, in)
	if err != nil {
		return nil, "", fmt.Errorf("list audit: %w", err)
	}
	for _, item := range out.Items {
		bodies = append(bodies, []byte(readString(item, "body")))
	}
	if sk, ok := out.LastEvaluatedKey["sk"].(*types.AttributeValueMemberS); ok {
		last = sk.Value
	}
	return bodies, last, nil
}

func readString(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

// ListUnitEntries reads the newest entries of some units: one query per unit on its index items, merged by time,
// then the entries themselves in one batch read.
func (a *Audit) ListUnitEntries(ctx context.Context, units []string, before string, limit int) (bodies [][]byte, last string, err error) {
	refs := []indexRef{}
	for _, u := range units {
		got, err := a.queryIndex(ctx, u, before, limit)
		if err != nil {
			return nil, "", err
		}
		refs = append(refs, got...)
	}
	slices.SortFunc(refs, func(x, y indexRef) int { return strings.Compare(y.sk, x.sk) })
	refs = slices.CompactFunc(refs, func(x, y indexRef) bool { return x.sk == y.sk })
	if len(refs) > limit {
		refs = refs[:limit]
		last = refs[limit-1].sk
	}
	bodies, err = a.readEntries(ctx, refs)
	return bodies, last, err
}

type indexRef struct{ ref, sk string }

func (a *Audit) queryIndex(ctx context.Context, unit, before string, limit int) ([]indexRef, error) {
	values := map[string]types.AttributeValue{":pk": attrS(audit.IndexKey(unit))}
	cond := "pk = :pk AND begins_with(sk, :t)"
	values[":t"] = attrS(audit.SortPrefix)
	if before != "" {
		cond, values[":before"] = "pk = :pk AND sk < :before", attrS(before)
		delete(values, ":t")
	}
	out, err := a.client.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(a.table), KeyConditionExpression: aws.String(cond),
		ExpressionAttributeValues: values, ScanIndexForward: aws.Bool(false), Limit: aws.Int32(int32(limit + 1))})
	if err != nil {
		return nil, fmt.Errorf("list the audit index of %s: %w", unit, err)
	}
	refs := make([]indexRef, 0, len(out.Items))
	for _, it := range out.Items {
		refs = append(refs, indexRef{ref: readString(it, "ref"), sk: readString(it, "sk")})
	}
	return refs, nil
}

func (a *Audit) readEntries(ctx context.Context, refs []indexRef) ([][]byte, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	keys := make([]map[string]types.AttributeValue, 0, len(refs))
	for _, r := range refs {
		keys = append(keys, map[string]types.AttributeValue{"pk": attrS(r.ref), "sk": attrS(r.sk)})
	}
	bySK := map[string]string{}
	request := map[string]types.KeysAndAttributes{a.table: {Keys: keys}}
	for tries := 0; len(request) > 0 && tries < 5; tries++ {
		out, err := a.client.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{RequestItems: request})
		if err != nil {
			return nil, fmt.Errorf("read audit entries: %w", err)
		}
		for _, it := range out.Responses[a.table] {
			bySK[readString(it, "sk")] = readString(it, "body")
		}
		request = out.UnprocessedKeys
	}
	bodies := make([][]byte, 0, len(refs))
	for _, r := range refs {
		if b, ok := bySK[r.sk]; ok {
			bodies = append(bodies, []byte(b))
		}
	}
	return bodies, nil
}

// BackfillIndex writes an index item for each entry that has none, from the entry's unit field. It writes only
// index items, each with a condition, and never touches an entry; a second run writes nothing.
func (a *Audit) BackfillIndex(ctx context.Context) (written, skipped int, err error) {
	var start map[string]types.AttributeValue
	for {
		out, err := a.client.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(a.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :t)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": attrS(AuditKey(a.stage)), ":t": attrS(audit.SortPrefix)}, ExclusiveStartKey: start})
		if err != nil {
			return written, skipped, fmt.Errorf("list audit entries: %w", err)
		}
		for _, it := range out.Items {
			added, err := a.addIndex(ctx, it)
			if err != nil {
				return written, skipped, err
			}
			if added {
				written++
			} else {
				skipped++
			}
		}
		if len(out.LastEvaluatedKey) == 0 {
			return written, skipped, nil
		}
		start = out.LastEvaluatedKey
	}
}

func (a *Audit) addIndex(ctx context.Context, entry map[string]types.AttributeValue) (bool, error) {
	unit := cmp.Or(readString(entry, "unit"), audit.RootUnit)
	path, err := a.readPath(ctx, unit)
	if err != nil {
		return false, err
	}
	sk := readString(entry, "sk")
	_, err = a.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(a.table), Item: indexItem(readString(entry, "pk"), sk, unit, path, readString(entry, "at")),
		ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("write the audit index of %s: %w", sk, err)
	}
	return true, nil
}
