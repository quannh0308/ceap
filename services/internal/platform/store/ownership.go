package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const noticeDays = 30

func StewardKey(sub string) string { return "STEWARD#" + sub }

func UnitGrantsKey(unit string) string { return "UNITGRANTS#" + unit }

func InboxKey(dataset string) string { return "INBOX#" + dataset }

func NoticeKey(unit string) string { return "NOTICE#" + unit }

func fromGrantItem(r *grantItem) org.Grant {
	rest := strings.TrimPrefix(r.PK, "GRANT#")
	kind, id, _ := strings.Cut(rest, "#")
	return org.Grant{Kind: strings.ToLower(kind), ID: id, Unit: strings.TrimPrefix(r.SK, "UNIT#"), Level: r.Level, JoinHashed: r.JoinHashed,
		Expires: parseTime(r.Expires), Owner: r.Owner, Warned: r.Warned}
}

func decodeGrants(items []map[string]types.AttributeValue) ([]org.Grant, error) {
	var rows []grantItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode grants: %w", err)
	}
	out := make([]org.Grant, 0, len(rows))
	for i := range rows {
		out = append(out, fromGrantItem(&rows[i]))
	}
	return out, nil
}

// MoveOwner points an owner item at another unit, only while it still names the unit it is moved from.
func (s *Orgs) MoveOwner(ctx context.Context, o org.Owner, from string) error {
	raw, err := attributevalue.MarshalMap(toOwnerItem(o))
	if err != nil {
		return fmt.Errorf("encode owner: %w", err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw,
		ConditionExpression:       aws.String("#u = :from"),
		ExpressionAttributeNames:  map[string]string{"#u": "unit"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":from": stringValue(from)}})
	var changed *types.ConditionalCheckFailedException
	if errors.As(err, &changed) {
		return org.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("move %s %s: %w", o.Kind, o.ID, err)
	}
	return nil
}

// SetSteward rewrites an owner item with a new steward, only while it exists and names the same unit.
func (s *Orgs) SetSteward(ctx context.Context, o org.Owner) error { return s.MoveOwner(ctx, o, o.Unit) }

func decodeOwners(items []map[string]types.AttributeValue) ([]org.Owner, error) {
	var rows []ownerItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode owners: %w", err)
	}
	out := make([]org.Owner, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		kind, id, _ := strings.Cut(r.PK, "#")
		out = append(out, org.Owner{Kind: strings.ToLower(kind), ID: id, Unit: r.Unit, Steward: r.Steward, At: parseTime(r.At)})
	}
	return out, nil
}

func (s *Orgs) ListUnitObjects(ctx context.Context, unit string) ([]org.Owner, error) {
	items, err := s.query(ctx, indexQuery(UnitIndex, "gsi2pk", UnitObjectsKey(unit)))
	if err != nil {
		return nil, fmt.Errorf("list objects of %s: %w", unit, err)
	}
	return decodeOwners(items)
}

func (s *Orgs) ListStewarded(ctx context.Context, sub string) ([]org.Owner, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", StewardKey(sub)))
	if err != nil {
		return nil, fmt.Errorf("list datasets stewarded by %s: %w", sub, err)
	}
	return decodeOwners(items)
}

func (s *Orgs) ListUnitGrants(ctx context.Context, unit string) ([]org.Grant, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", UnitGrantsKey(unit)))
	if err != nil {
		return nil, fmt.Errorf("list grants to %s: %w", unit, err)
	}
	return decodeGrants(items)
}

func (s *Orgs) PutGrant(ctx context.Context, g org.Grant) error {
	pk := GrantKey(g.Kind, g.ID)
	return s.put(ctx, grantItem{PK: pk, SK: UnitKey(g.Unit), Level: g.Level, JoinHashed: g.JoinHashed, Expires: formatTime(g.Expires),
		Owner: g.Owner, Warned: g.Warned, GSI1PK: UnitGrantsKey(g.Unit), GSI1SK: pk})
}

func (s *Orgs) DeleteGrant(ctx context.Context, kind, id, unit string) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: itemKey(GrantKey(kind, id), UnitKey(unit)),
		ConditionExpression: aws.String("attribute_exists(pk)")})
	var absent *types.ConditionalCheckFailedException
	if errors.As(err, &absent) {
		return fmt.Errorf("grant of %s on %s %s: %w", unit, kind, id, org.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("delete grant of %s on %s %s: %w", unit, kind, id, err)
	}
	return nil
}

type inboxItem struct {
	PK         string `dynamodbav:"pk"`
	SK         string `dynamodbav:"sk"`
	NeedID     string `dynamodbav:"needId"`
	What       string `dynamodbav:"what"`
	Status     string `dynamodbav:"status"`
	By         string `dynamodbav:"by"`
	At         string `dynamodbav:"at"`
	Channel    string `dynamodbav:"channel,omitempty"`
	AnsweredBy string `dynamodbav:"answeredBy,omitempty"`
	AnsweredAt string `dynamodbav:"answeredAt,omitempty"`
}

func toInboxItem(it org.InboxItem) inboxItem {
	out := inboxItem{PK: InboxKey(it.Dataset), SK: it.Key, NeedID: it.NeedID, What: it.What, Status: it.Status, By: it.By, At: formatTime(it.At),
		Channel: it.Channel, AnsweredBy: it.AnsweredBy}
	if !it.AnsweredAt.IsZero() {
		out.AnsweredAt = formatTime(it.AnsweredAt)
	}
	return out
}

func (s *Orgs) PutInbox(ctx context.Context, it org.InboxItem) error {
	return s.putNew(ctx, toInboxItem(it))
}

func (s *Orgs) UpdateInbox(ctx context.Context, it org.InboxItem) error {
	return s.put(ctx, toInboxItem(it))
}

func (s *Orgs) ListInbox(ctx context.Context, dataset string) ([]org.InboxItem, error) {
	items, err := s.query(ctx, &dynamodb.QueryInput{KeyConditionExpression: aws.String("pk = :pk"), ConsistentRead: aws.Bool(true),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(InboxKey(dataset))}})
	if err != nil {
		return nil, fmt.Errorf("list requests of %s: %w", dataset, err)
	}
	var rows []inboxItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode requests: %w", err)
	}
	out := make([]org.InboxItem, 0, len(rows))
	for i := range rows {
		r := &rows[i]
		out = append(out, org.InboxItem{Dataset: dataset, Key: r.SK, NeedID: r.NeedID, What: r.What, Status: r.Status, By: r.By, At: parseTime(r.At),
			Channel: r.Channel, AnsweredBy: r.AnsweredBy, AnsweredAt: parseTime(r.AnsweredAt)})
	}
	return out, nil
}

type noticeItem struct {
	PK   string `dynamodbav:"pk"`
	SK   string `dynamodbav:"sk"`
	Kind string `dynamodbav:"kind"`
	Text string `dynamodbav:"text"`
	At   string `dynamodbav:"at"`
	TTL  int64  `dynamodbav:"ttl"`
}

func (s *Orgs) PutNotice(ctx context.Context, n org.Notice) error {
	return s.put(ctx, noticeItem{PK: NoticeKey(n.Unit), SK: n.Key, Kind: n.Kind, Text: n.Text, At: formatTime(n.At),
		TTL: n.At.Add(noticeDays * 24 * time.Hour).Unix()})
}

func (s *Orgs) ListNotices(ctx context.Context, unit string) ([]org.Notice, error) {
	items, err := s.query(ctx, &dynamodb.QueryInput{KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(NoticeKey(unit))}})
	if err != nil {
		return nil, fmt.Errorf("list notices of %s: %w", unit, err)
	}
	var rows []noticeItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode notices: %w", err)
	}
	out := make([]org.Notice, 0, len(rows))
	for _, r := range rows {
		out = append(out, org.Notice{Unit: unit, Key: r.SK, Kind: r.Kind, Text: r.Text, At: parseTime(r.At)})
	}
	return out, nil
}
