package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	UnitIndex     = "gsi2"
	metaSK        = "META"
	ownerSK       = "OWNER"
	orgConfigPK   = "ORGCONFIG"
	enforceSK     = "ENFORCE"
	orgPagesLimit = 50
)

// OrgAPI is the DynamoDB client as the org records need it: one transaction for a unit move, deletes for units and members.
type OrgAPI interface {
	DynamoAPI
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
	TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
}

// Orgs keeps the organization, its units, members, people, owner items, grants and the stage switch.
type Orgs struct {
	client OrgAPI
	table  string
}

func NewOrgs(client OrgAPI, table string) *Orgs { return &Orgs{client: client, table: table} }

func OrgKey(id string) string { return "ORG#" + id }

func UnitKey(id string) string { return "UNIT#" + id }

func MemberKey(sub string) string { return "MEMBER#" + sub }

func PersonKey(sub string) string { return "PERSON#" + sub }

func UnitObjectsKey(unit string) string { return "UNITOBJ#" + unit }

func GrantKey(kind, id string) string { return "GRANT#" + strings.ToUpper(kind) + "#" + id }

func OwnerPK(kind, id string) string { return strings.ToUpper(kind) + "#" + id }

type orgItem struct {
	PK      string `dynamodbav:"pk"`
	SK      string `dynamodbav:"sk"`
	Name    string `dynamodbav:"name"`
	Root    string `dynamodbav:"root"`
	HashKey string `dynamodbav:"hashKey,omitempty"`
	Created string `dynamodbav:"created"`
}

type unitItem struct {
	PK     string `dynamodbav:"pk"`
	SK     string `dynamodbav:"sk"`
	Org    string `dynamodbav:"org"`
	Parent string `dynamodbav:"parent,omitempty"`
	Path   string `dynamodbav:"path"`
	Depth  int    `dynamodbav:"depth"`
	Name   string `dynamodbav:"name"`
	Kind   string `dynamodbav:"kind"`
	Rev    int    `dynamodbav:"rev"`
	GSI1PK string `dynamodbav:"gsi1pk"`
	GSI1SK string `dynamodbav:"gsi1sk"`

	Channel       string `dynamodbav:"channel,omitempty"`
	ChannelURL    string `dynamodbav:"channelUrl,omitempty"`
	ChannelSecret string `dynamodbav:"channelSecret,omitempty"`

	AIUSDMonth       *float64 `dynamodbav:"aiUsdMonth,omitempty"`
	GlueUSDMonth     *float64 `dynamodbav:"glueUsdMonth,omitempty"`
	AutoTrainFirst   *bool    `dynamodbav:"autoTrainFirst,omitempty"`
	ExperimentUSD    *float64 `dynamodbav:"experimentUsd,omitempty"`
	ExperimentTrials *int     `dynamodbav:"experimentTrials,omitempty"`
	AsksPerPerson30d *int     `dynamodbav:"asksPerPerson30d,omitempty"`
	QuietFrom        *int     `dynamodbav:"quietFrom,omitempty"`
	QuietTo          *int     `dynamodbav:"quietTo,omitempty"`
}

type memberItem struct {
	PK     string `dynamodbav:"pk"`
	SK     string `dynamodbav:"sk"`
	Role   string `dynamodbav:"role"`
	Org    string `dynamodbav:"org"`
	Email  string `dynamodbav:"email,omitempty"`
	By     string `dynamodbav:"by"`
	At     string `dynamodbav:"at"`
	GSI1PK string `dynamodbav:"gsi1pk"`
	GSI1SK string `dynamodbav:"gsi1sk"`
}

type personItem struct {
	PK     string `dynamodbav:"pk"`
	SK     string `dynamodbav:"sk"`
	Org    string `dynamodbav:"org"`
	Email  string `dynamodbav:"email,omitempty"`
	At     string `dynamodbav:"at"`
	GSI1PK string `dynamodbav:"gsi1pk"`
	GSI1SK string `dynamodbav:"gsi1sk"`
}

type ownerItem struct {
	PK      string `dynamodbav:"pk"`
	SK      string `dynamodbav:"sk"`
	Org     string `dynamodbav:"org"`
	Unit    string `dynamodbav:"unit"`
	Steward string `dynamodbav:"steward,omitempty"`
	At      string `dynamodbav:"at"`
	GSI2PK  string `dynamodbav:"gsi2pk"`
	GSI2SK  string `dynamodbav:"gsi2sk"`
	GSI1PK  string `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK  string `dynamodbav:"gsi1sk,omitempty"`
}

type grantItem struct {
	PK         string `dynamodbav:"pk"`
	SK         string `dynamodbav:"sk"`
	Level      string `dynamodbav:"level"`
	JoinHashed bool   `dynamodbav:"joinHashed"`
	Expires    string `dynamodbav:"expires"`
	Owner      string `dynamodbav:"owner,omitempty"`
	Warned     bool   `dynamodbav:"warned,omitempty"`
	GSI1PK     string `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK     string `dynamodbav:"gsi1sk,omitempty"`
}

func stringValue(v string) *types.AttributeValueMemberS {
	return &types.AttributeValueMemberS{Value: v}
}

func itemKey(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": stringValue(pk), "sk": stringValue(sk)}
}

func (s *Orgs) get(ctx context.Context, pk, sk string, out any) (bool, error) {
	got, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: itemKey(pk, sk), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return false, fmt.Errorf("get %s %s: %w", pk, sk, err)
	}
	if len(got.Item) == 0 {
		return false, nil
	}
	return true, attributevalue.UnmarshalMap(got.Item, out)
}

// putNew writes an item only when its key is free; a taken key gives org.ErrExists.
func (s *Orgs) putNew(ctx context.Context, item any) error {
	raw, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode item: %w", err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return org.ErrExists
	}
	if err != nil {
		return fmt.Errorf("put item: %w", err)
	}
	return nil
}

func (s *Orgs) put(ctx context.Context, item any) error {
	raw, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode item: %w", err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw}); err != nil {
		return fmt.Errorf("put item: %w", err)
	}
	return nil
}

func (s *Orgs) query(ctx context.Context, in *dynamodb.QueryInput) ([]map[string]types.AttributeValue, error) {
	in.TableName = aws.String(s.table)
	var out []map[string]types.AttributeValue
	for page := 0; page < orgPagesLimit; page++ {
		got, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query: %w", err)
		}
		out = append(out, got.Items...)
		if in.ExclusiveStartKey = got.LastEvaluatedKey; in.ExclusiveStartKey == nil {
			break
		}
	}
	return out, nil
}

func indexQuery(index, attr, value string) *dynamodb.QueryInput {
	return &dynamodb.QueryInput{IndexName: aws.String(index), KeyConditionExpression: aws.String(attr + " = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(value)}}
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func (s *Orgs) GetOrg(ctx context.Context, id string) (org.Org, bool, error) {
	var it orgItem
	found, err := s.get(ctx, OrgKey(id), metaSK, &it)
	if err != nil || !found {
		return org.Org{}, false, err
	}
	return org.Org{ID: id, Name: it.Name, Root: it.Root, HashKey: it.HashKey, Created: parseTime(it.Created)}, true, nil
}

// PutOrg writes the organization once.
func (s *Orgs) PutOrg(ctx context.Context, o org.Org) error {
	return s.putNew(ctx, orgItem{PK: OrgKey(o.ID), SK: metaSK, Name: o.Name, Root: o.Root, HashKey: o.HashKey, Created: formatTime(o.Created)})
}

func toUnitItem(u org.Unit) unitItem {
	ch, l := org.Channel{}, u.Limits()
	if c := u.Channel(); c != nil {
		ch = *c
	}
	it := unitItem{PK: UnitKey(u.ID), SK: metaSK, Org: u.Org, Parent: u.Parent, Path: "/" + strings.Join(u.Path, "/"), Depth: u.Depth(),
		Name: u.Name, Kind: u.Kind, Rev: u.Rev, GSI1PK: "ORGUNITS#" + u.Org, GSI1SK: u.ID,
		Channel: ch.Kind, ChannelURL: ch.URL, ChannelSecret: ch.SecretName,
		AIUSDMonth: l.AIUSDMonth, GlueUSDMonth: l.GlueUSDMonth, AsksPerPerson30d: l.AsksPerPerson30d, AutoTrainFirst: l.AutoTrainFirst,
		ExperimentUSD: l.ExperimentUSD, ExperimentTrials: l.ExperimentTrials}
	if q := l.Quiet; q != nil {
		it.QuietFrom, it.QuietTo = &q.From, &q.To
	}
	return it
}

func fromUnitItem(it unitItem) org.Unit {
	return org.Unit{ID: strings.TrimPrefix(it.PK, "UNIT#"), Org: it.Org, Parent: it.Parent, Path: strings.Split(strings.TrimPrefix(it.Path, "/"), "/"),
		Name: it.Name, Kind: it.Kind, Rev: it.Rev, Settings: readSettings(it)}
}

func readSettings(it unitItem) *org.Settings {
	ch, l := readChannel(it), readLimits(it)
	if ch == nil && l == (org.Limits{}) {
		return nil
	}
	return &org.Settings{Channel: ch, Limits: l}
}

func readLimits(it unitItem) org.Limits {
	l := org.Limits{AIUSDMonth: it.AIUSDMonth, GlueUSDMonth: it.GlueUSDMonth, AsksPerPerson30d: it.AsksPerPerson30d, AutoTrainFirst: it.AutoTrainFirst,
		ExperimentUSD: it.ExperimentUSD, ExperimentTrials: it.ExperimentTrials}
	if it.QuietFrom != nil && it.QuietTo != nil {
		l.Quiet = &org.Quiet{From: *it.QuietFrom, To: *it.QuietTo}
	}
	return l
}

func readChannel(it unitItem) *org.Channel {
	if it.Channel == "" {
		return nil
	}
	return &org.Channel{Kind: it.Channel, URL: it.ChannelURL, SecretName: it.ChannelSecret}
}

func (s *Orgs) ListUnits(ctx context.Context, orgID string) ([]org.Unit, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", "ORGUNITS#"+orgID))
	if err != nil {
		return nil, fmt.Errorf("list units: %w", err)
	}
	var rows []unitItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode units: %w", err)
	}
	out := make([]org.Unit, 0, len(rows))
	for i := range rows {
		out = append(out, fromUnitItem(rows[i]))
	}
	return out, nil
}

// PutUnit writes a new unit; a taken id gives org.ErrExists.
func (s *Orgs) PutUnit(ctx context.Context, u org.Unit) error { return s.putNew(ctx, toUnitItem(u)) }

// SaveUnits rewrites changed units in one transaction, each only when its stored rev is the one before.
func (s *Orgs) SaveUnits(ctx context.Context, units []org.Unit) error {
	items := make([]types.TransactWriteItem, 0, len(units))
	for _, u := range units {
		raw, err := attributevalue.MarshalMap(toUnitItem(u))
		if err != nil {
			return fmt.Errorf("encode unit %s: %w", u.ID, err)
		}
		items = append(items, types.TransactWriteItem{Put: &types.Put{TableName: aws.String(s.table), Item: raw,
			ConditionExpression:       aws.String("rev = :rev"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":rev": &types.AttributeValueMemberN{Value: strconv.Itoa(u.Rev - 1)}}}})
	}
	_, err := s.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: items})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) {
		return org.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("save %d units: %w", len(units), err)
	}
	return nil
}

func (s *Orgs) DeleteUnit(ctx context.Context, u org.Unit) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: itemKey(UnitKey(u.ID), metaSK),
		ConditionExpression:       aws.String("rev = :rev"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":rev": &types.AttributeValueMemberN{Value: strconv.Itoa(u.Rev)}}})
	var changed *types.ConditionalCheckFailedException
	if errors.As(err, &changed) {
		return org.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("delete unit %s: %w", u.ID, err)
	}
	return nil
}

func (s *Orgs) CountUnitObjects(ctx context.Context, unit string) (int, error) {
	in := indexQuery(UnitIndex, "gsi2pk", UnitObjectsKey(unit))
	in.Select = types.SelectCount
	in.TableName = aws.String(s.table)
	got, err := s.client.Query(ctx, in)
	if err != nil {
		return 0, fmt.Errorf("count objects of %s: %w", unit, err)
	}
	return int(got.Count), nil
}

func toMember(it memberItem, unit string) org.Member {
	return org.Member{Sub: strings.TrimPrefix(it.PK, "MEMBER#"), Unit: unit, Role: org.Role(it.Role), Email: it.Email, By: it.By, At: parseTime(it.At)}
}

func (s *Orgs) decodeMembers(items []map[string]types.AttributeValue) ([]org.Member, error) {
	var rows []memberItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode members: %w", err)
	}
	out := make([]org.Member, 0, len(rows))
	for i := range rows {
		out = append(out, toMember(rows[i], strings.TrimPrefix(rows[i].SK, "UNIT#")))
	}
	return out, nil
}

func (s *Orgs) ListMemberships(ctx context.Context, sub string) ([]org.Member, error) {
	items, err := s.query(ctx, &dynamodb.QueryInput{KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :u)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(MemberKey(sub)), ":u": stringValue("UNIT#")}})
	if err != nil {
		return nil, fmt.Errorf("list roles of %s: %w", sub, err)
	}
	return s.decodeMembers(items)
}

func (s *Orgs) ListUnitMembers(ctx context.Context, unit string) ([]org.Member, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", "UNITMEMBERS#"+unit))
	if err != nil {
		return nil, fmt.Errorf("list members of %s: %w", unit, err)
	}
	return s.decodeMembers(items)
}

func toMemberItem(m org.Member) memberItem {
	return memberItem{PK: MemberKey(m.Sub), SK: UnitKey(m.Unit), Role: string(m.Role), Org: org.DefaultOrg, Email: m.Email, By: m.By, At: formatTime(m.At),
		GSI1PK: "UNITMEMBERS#" + m.Unit, GSI1SK: m.Sub}
}

func (s *Orgs) PutMember(ctx context.Context, m org.Member) error { return s.put(ctx, toMemberItem(m)) }

// PutNewMember writes a role only when the person has none on that unit; a role already there gives org.ErrExists.
func (s *Orgs) PutNewMember(ctx context.Context, m org.Member) error {
	return s.putNew(ctx, toMemberItem(m))
}

func (s *Orgs) DeleteMember(ctx context.Context, sub, unit string) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: itemKey(MemberKey(sub), UnitKey(unit)),
		ConditionExpression: aws.String("attribute_exists(pk)")})
	var absent *types.ConditionalCheckFailedException
	if errors.As(err, &absent) {
		return fmt.Errorf("role of %s on %s: %w", sub, unit, org.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("delete role of %s on %s: %w", sub, unit, err)
	}
	return nil
}

func (s *Orgs) ListPeople(ctx context.Context, orgID string) ([]org.Person, error) {
	items, err := s.query(ctx, indexQuery(RunIndex, "gsi1pk", "PEOPLE#"+orgID))
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	var rows []personItem
	if err := attributevalue.UnmarshalListOfMaps(items, &rows); err != nil {
		return nil, fmt.Errorf("decode people: %w", err)
	}
	out := make([]org.Person, 0, len(rows))
	for _, r := range rows {
		out = append(out, org.Person{Sub: strings.TrimPrefix(r.PK, "PERSON#"), Email: r.Email})
	}
	return out, nil
}

// PutPerson records a person once; a person already recorded is kept as it is.
func (s *Orgs) PutPerson(ctx context.Context, orgID string, p org.Person) error {
	if err := s.PutNewPerson(ctx, orgID, p); !errors.Is(err, org.ErrExists) {
		return err
	}
	return nil
}

// PutNewPerson records a person only when absent; a person already recorded gives org.ErrExists.
func (s *Orgs) PutNewPerson(ctx context.Context, orgID string, p org.Person) error {
	return s.putNew(ctx, personItem{PK: PersonKey(p.Sub), SK: metaSK, Org: orgID, Email: p.Email, At: formatTime(time.Now()), GSI1PK: "PEOPLE#" + orgID, GSI1SK: p.Sub})
}

func (s *Orgs) GetOwner(ctx context.Context, kind, id string) (org.Owner, bool, error) {
	var it ownerItem
	found, err := s.get(ctx, OwnerPK(kind, id), ownerSK, &it)
	if err != nil || !found {
		return org.Owner{}, false, err
	}
	return org.Owner{Kind: kind, ID: id, Unit: it.Unit, Steward: it.Steward, At: parseTime(it.At)}, true, nil
}

// PutOwner writes an object's owner item once; an object that already has one gives org.ErrExists.
func (s *Orgs) PutOwner(ctx context.Context, o org.Owner) error {
	return s.putNew(ctx, toOwnerItem(o))
}

func toOwnerItem(o org.Owner) ownerItem {
	pk := OwnerPK(o.Kind, o.ID)
	it := ownerItem{PK: pk, SK: ownerSK, Org: org.DefaultOrg, Unit: o.Unit, Steward: o.Steward, At: formatTime(o.At),
		GSI2PK: UnitObjectsKey(o.Unit), GSI2SK: pk}
	if o.Steward != "" {
		it.GSI1PK, it.GSI1SK = StewardKey(o.Steward), pk
	}
	return it
}

func (s *Orgs) ListGrants(ctx context.Context, kind, id string) ([]org.Grant, error) {
	items, err := s.query(ctx, &dynamodb.QueryInput{KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": stringValue(GrantKey(kind, id))}})
	if err != nil {
		return nil, fmt.Errorf("list grants of %s %s: %w", kind, id, err)
	}
	return decodeGrants(items)
}

type modeItem struct {
	PK   string `dynamodbav:"pk"`
	SK   string `dynamodbav:"sk"`
	Mode string `dynamodbav:"mode"`
}

func (s *Orgs) GetMode(ctx context.Context) (org.Mode, bool, error) {
	var it modeItem
	found, err := s.get(ctx, orgConfigPK, enforceSK, &it)
	if err != nil || !found {
		return "", false, err
	}
	return org.Mode(it.Mode), true, nil
}

func (s *Orgs) PutMode(ctx context.Context, m org.Mode) error {
	return s.put(ctx, modeItem{PK: orgConfigPK, SK: enforceSK, Mode: string(m)})
}

// PutNewMode sets the stage switch only when it was never set.
func (s *Orgs) PutNewMode(ctx context.Context, m org.Mode) error {
	return s.putNew(ctx, modeItem{PK: orgConfigPK, SK: enforceSK, Mode: string(m)})
}

// OrgTrailAPI is the client of the org records and of the audit trail they write to.
type OrgTrailAPI interface {
	OrgAPI
	BatchGetItem(ctx context.Context, in *dynamodb.BatchGetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error)
}

// NewOrgManager builds the tree and role manager of one stage over its state table.
func NewOrgManager(client OrgTrailAPI, table, stage string) *org.Manager {
	orgs := NewOrgs(client, table)
	return &org.Manager{Store: orgs, Records: orgs, Resolver: org.NewResolver(orgs, time.Now), Trail: NewAudit(client, table, stage).Trail(time.Now), Now: time.Now}
}
