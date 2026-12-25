package modelrecipe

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
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	RecipePrefix  = "RECIPE#"
	familyPrefix  = "RECIPES#"
	LiveKey       = "LIVE"
	VersionPrefix = "VERSION#"
	ModelPrefix   = "MODEL#"
	BlockPrefix   = "BLOCK#"
	MovePrefix    = "MOVE#"
	RunPrefix     = "RUN#"
	FailsPrefix   = "FAILS#"
	PairsPrefix   = "PAIRS#"
	ChampionKey   = "CHAMPION"
	LineagePrefix = "LINEAGE#"
	SlotPrefix    = "SMSLOT#"
	SlotsKey      = "SMSLOTS"
)

var (
	ErrExists   = errors.New("already stored; a stored version never changes")
	ErrNotFound = errors.New("not found")
	ErrMoved    = errors.New("the live pointer moved since it was read")
)

type DynamoAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

type ObjectAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type Store struct {
	db      DynamoAPI
	objects ObjectAPI
	table   string
	bucket  string
	Now     func() time.Time
	// PostMoveHooks run after each stored move, in order.
	PostMoveHooks []PostMoveHook
}

func NewStore(db DynamoAPI, objects ObjectAPI, table, bucket string) *Store {
	return &Store{db: db, objects: objects, table: table, bucket: bucket, Now: time.Now}
}

type ModelRef struct {
	Version int    `json:"version" dynamodbav:"version"`
	Ref     string `json:"ref,omitempty" dynamodbav:"ref,omitempty"`
	Path    string `json:"path,omitempty" dynamodbav:"path,omitempty"`
}

type Live struct {
	RecipeVersion int       `json:"recipeVersion" dynamodbav:"recipeVersion"`
	Champion      ModelRef  `json:"championModel" dynamodbav:"championModel"`
	AcceptedBy    string    `json:"acceptedBy" dynamodbav:"acceptedBy"`
	AcceptedAt    time.Time `json:"acceptedAt" dynamodbav:"acceptedAt"`
	ArmSalt       string    `json:"armSalt" dynamodbav:"armSalt"`
}

type Version struct {
	Version int       `json:"version" dynamodbav:"version"`
	Body    string    `json:"body" dynamodbav:"body"`
	MadeBy  string    `json:"madeBy" dynamodbav:"madeBy"`
	MadeHow string    `json:"madeHow" dynamodbav:"madeHow"`
	From    int       `json:"from,omitempty" dynamodbav:"from,omitempty"`
	At      time.Time `json:"at" dynamodbav:"at"`
}

func (v Version) Recipe() (Recipe, error) { return Parse([]byte(v.Body)) }

type Model struct {
	Version       int       `json:"version" dynamodbav:"version"`
	RecipeVersion int       `json:"recipeVersion" dynamodbav:"recipeVersion"`
	Ref           string    `json:"ref" dynamodbav:"ref"`
	Path          string    `json:"path" dynamodbav:"path"`
	JudgeKey      string    `json:"judgeKey,omitempty" dynamodbav:"judgeKey,omitempty"`
	Passed        bool      `json:"passed" dynamodbav:"passed"`
	TrainedAt     time.Time `json:"trainedAt" dynamodbav:"trainedAt"`
	Made
}

// Made says how a model version was made; an item written before milestone 51 has none of it and reads "not recorded".
type Made struct {
	InputKind      string   `json:"inputKind,omitempty" dynamodbav:"inputKind,omitempty"`
	InputKinds     []string `json:"inputKinds,omitempty" dynamodbav:"inputKinds,omitempty"`
	Learner        string   `json:"learner,omitempty" dynamodbav:"learner,omitempty"`
	Backend        string   `json:"backend,omitempty" dynamodbav:"backend,omitempty"`
	Split          string   `json:"split,omitempty" dynamodbav:"split,omitempty"`
	Artifacts      []string `json:"artifacts,omitempty" dynamodbav:"artifacts,omitempty"`
	DataVersion    int      `json:"dataVersion,omitempty" dynamodbav:"dataVersion,omitempty"`
	SnapshotID     string   `json:"snapshotId,omitempty" dynamodbav:"snapshotId,omitempty"`
	ManifestSHA256 string   `json:"manifestSha256,omitempty" dynamodbav:"manifestSha256,omitempty"`
	CodeVersion    string   `json:"codeVersion,omitempty" dynamodbav:"codeVersion,omitempty"`
	JobArn         string   `json:"jobArn,omitempty" dynamodbav:"jobArn,omitempty"`
	ImageDigest    string   `json:"imageDigest,omitempty" dynamodbav:"imageDigest,omitempty"`
	Embedding      string   `json:"embedding,omitempty" dynamodbav:"embedding,omitempty"`
	ServingModes   []string `json:"servingModes,omitempty" dynamodbav:"servingModes,omitempty"`
	EndpointName   string   `json:"endpointName,omitempty" dynamodbav:"endpointName,omitempty"`
	EndpointTag    string   `json:"endpointTag,omitempty" dynamodbav:"endpointTag,omitempty"`
	PackageArn     string   `json:"packageArn,omitempty" dynamodbav:"packageArn,omitempty"`
	CardKey        string   `json:"cardKey,omitempty" dynamodbav:"cardKey,omitempty"`
}

// Words is each field of Made as a person reads it, "not recorded" for an absent one.
func (m Made) Words() map[string]string {
	or := func(v string) string {
		if v == "" {
			return NotRecorded
		}
		return v
	}
	list := func(v []string) string { return or(strings.Join(v, ", ")) }
	data := NotRecorded
	if m.DataVersion > 0 {
		data = strconv.Itoa(m.DataVersion)
	}
	return map[string]string{"inputKind": or(m.InputKind), "learner": or(m.Learner), "backend": or(m.Backend), "split": or(m.Split),
		"artifacts": list(m.Artifacts), "dataVersion": data, "snapshotId": or(m.SnapshotID), "manifestSha256": or(m.ManifestSHA256),
		"codeVersion": or(m.CodeVersion), "jobArn": or(m.JobArn), "imageDigest": or(m.ImageDigest), "embedding": or(m.Embedding),
		"servingModes": list(m.ServingModes), "endpointName": or(m.EndpointName), "endpointTag": or(m.EndpointTag),
		"packageArn": or(m.PackageArn), "cardKey": or(m.CardKey)}
}

type BlockVersion struct {
	Block    string `json:"block" dynamodbav:"block"`
	Version  int    `json:"version" dynamodbav:"version"`
	Body     string `json:"body" dynamodbav:"body"`
	Contract string `json:"contract" dynamodbav:"contract"`
	Checks   string `json:"checks,omitempty" dynamodbav:"checks,omitempty"`
}

func versionKey(n int) string { return fmt.Sprintf("%s%06d", VersionPrefix, n) }
func modelKey(n int) string   { return fmt.Sprintf("%s%06d", ModelPrefix, n) }
func PairsKey(n int) string   { return fmt.Sprintf("%s%06d", PairsPrefix, n) }
func blockKey(b string, n int) string {
	return fmt.Sprintf("%s%s#%06d", BlockPrefix, b, n)
}

func key(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}
}

func (s *Store) putNew(ctx context.Context, pk, sk string, v any) error {
	item, err := attributevalue.MarshalMap(v)
	if err != nil {
		return fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: pk}, &types.AttributeValueMemberS{Value: sk}
	_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(sk)")})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return fmt.Errorf("%s/%s: %w", pk, sk, ErrExists)
	}
	if err != nil {
		return fmt.Errorf("put %s/%s: %w", pk, sk, err)
	}
	return nil
}

func (s *Store) get(ctx context.Context, pk, sk string, v any) error {
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: key(pk, sk), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return fmt.Errorf("get %s/%s: %w", pk, sk, err)
	}
	if len(out.Item) == 0 {
		return fmt.Errorf("%s/%s: %w", pk, sk, ErrNotFound)
	}
	if err := attributevalue.UnmarshalMap(out.Item, v); err != nil {
		return fmt.Errorf("decode %s/%s: %w", pk, sk, err)
	}
	return nil
}

// query reads the items of one partition whose sort key starts with prefix; an empty prefix reads the whole partition,
// since DynamoDB refuses an empty begins_with value.
func (s *Store) query(ctx context.Context, pk, prefix string, forward bool, limit int32) ([]map[string]types.AttributeValue, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :p"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: pk}},
		ScanIndexForward:          aws.Bool(forward), ConsistentRead: aws.Bool(true)}
	if prefix != "" {
		in.KeyConditionExpression = aws.String("pk = :p AND begins_with(sk, :s)")
		in.ExpressionAttributeValues[":s"] = &types.AttributeValueMemberS{Value: prefix}
	}
	if limit > 0 {
		in.Limit = aws.Int32(limit)
	}
	var items []map[string]types.AttributeValue
	for {
		out, err := s.db.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query %s %s: %w", pk, prefix, err)
		}
		items = append(items, out.Items...)
		if out.LastEvaluatedKey == nil || (limit > 0 && int32(len(items)) >= limit) {
			return items, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func (s *Store) PutVersion(ctx context.Context, r Recipe, v Version) error {
	body, err := r.Encode()
	if err != nil {
		return err
	}
	v.Body = string(body)
	if v.At.IsZero() {
		v.At = s.Now().UTC()
	}
	if err := s.putNew(ctx, RecipePrefix+r.RecipeID, versionKey(v.Version), v); err != nil {
		return err
	}
	if v.Version == 1 {
		idx := struct {
			Title   string `dynamodbav:"title"`
			Purpose string `dynamodbav:"purpose"`
		}{r.Title, r.Purpose}
		if err := s.putNew(ctx, familyPrefix+r.Family, RecipePrefix+r.RecipeID, idx); err != nil && !errors.Is(err, ErrExists) {
			return err
		}
	}
	return nil
}

func (s *Store) NextVersion(ctx context.Context, recipeID string) (int, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, VersionPrefix, false, 1)
	if err != nil || len(items) == 0 {
		return 1, err
	}
	var v Version
	if err := attributevalue.UnmarshalMap(items[0], &v); err != nil {
		return 0, fmt.Errorf("decode the newest version of %s: %w", recipeID, err)
	}
	return v.Version + 1, nil
}

func (s *Store) GetVersion(ctx context.Context, recipeID string, n int) (Version, error) {
	var v Version
	err := s.get(ctx, RecipePrefix+recipeID, versionKey(n), &v)
	return v, err
}

func (s *Store) Versions(ctx context.Context, recipeID string) ([]Version, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, VersionPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	var out []Version
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

func (s *Store) PutModel(ctx context.Context, recipeID string, m Model) error {
	if m.TrainedAt.IsZero() {
		m.TrainedAt = s.Now().UTC()
	}
	return s.putNew(ctx, RecipePrefix+recipeID, modelKey(m.Version), m)
}

func (s *Store) GetModel(ctx context.Context, recipeID string, n int) (Model, error) {
	var m Model
	err := s.get(ctx, RecipePrefix+recipeID, modelKey(n), &m)
	return m, err
}

func (s *Store) PutBlock(ctx context.Context, recipeID string, b BlockVersion) error {
	return s.putNew(ctx, RecipePrefix+recipeID, blockKey(b.Block, b.Version), b)
}

func (s *Store) GetLive(ctx context.Context, recipeID string) (Live, error) {
	var l Live
	err := s.get(ctx, RecipePrefix+recipeID, LiveKey, &l)
	return l, err
}

func (s *Store) PutPairs(ctx context.Context, recipeID string, recipeVersion int, pairs []Pair) error {
	return s.putNew(ctx, RecipePrefix+recipeID, PairsKey(recipeVersion), struct {
		Pairs []Pair `dynamodbav:"pairs"`
	}{pairs})
}

func (s *Store) GetPairs(ctx context.Context, recipeID string, recipeVersion int) ([]Pair, error) {
	var item struct {
		Pairs []Pair `dynamodbav:"pairs"`
	}
	return item.Pairs, s.get(ctx, RecipePrefix+recipeID, PairsKey(recipeVersion), &item)
}

type Summary struct {
	RecipeID string `json:"recipeId"`
	Title    string `json:"title"`
	Purpose  string `json:"purpose"`
	// Hidden is whether a person hid the recipe from the family's list; nothing of it is deleted.
	Hidden bool `json:"hidden,omitempty"`
}

// PageCheck is what CEAP's own check found in the lines a recipe's pages show after its newest run.
type PageCheck struct {
	RecipeID string    `dynamodbav:"recipeId"`
	Title    string    `dynamodbav:"title"`
	RunID    string    `dynamodbav:"runId"`
	Hits     []string  `dynamodbav:"hits"`
	At       time.Time `dynamodbav:"at"`
	// Kind is "write" for the check of an owner action a page offers, and empty for the check of a run's lines.
	Kind string `dynamodbav:"kind,omitempty"`
}

const checkPrefix = "CHECK#"

// PutPageCheck records the check of a recipe's newest run under its family, replacing the one before, so a recipe
// whose lines read well again has no hits.
func (s *Store) PutPageCheck(ctx context.Context, family string, c PageCheck) error {
	item, err := attributevalue.MarshalMap(c)
	if err != nil {
		return err
	}
	item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: familyPrefix + family}, &types.AttributeValueMemberS{Value: checkPrefix + c.RecipeID}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put the page check of %s: %w", c.RecipeID, err)
	}
	return nil
}

// DeletePageCheck clears the hits of a check whose subject reads well again; a check that was never recorded stays
// unwritten, so a page that always read well writes nothing.
func (s *Store) DeletePageCheck(ctx context.Context, family, id string) error {
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(familyPrefix+family, checkPrefix+id),
		UpdateExpression: aws.String("SET #h = :none"), ConditionExpression: aws.String("attribute_exists(sk)"),
		ExpressionAttributeNames:  map[string]string{"#h": "hits"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":none": &types.AttributeValueMemberL{Value: []types.AttributeValue{}}}})
	var missing *types.ConditionalCheckFailedException
	if errors.As(err, &missing) {
		return nil
	}
	return err
}

// PageChecks are the page checks of a family's recipes.
func (s *Store) PageChecks(ctx context.Context, family string) ([]PageCheck, error) {
	items, err := s.query(ctx, familyPrefix+family, checkPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	var out []PageCheck
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

// SetHidden hides a recipe from its family's list, or shows it again. The recipe, its runs and its live pointer stay.
func (s *Store) SetHidden(ctx context.Context, family, recipeID string, hidden bool) error {
	vals, err := attributevalue.MarshalMap(map[string]any{":h": hidden})
	if err != nil {
		return err
	}
	_, err = s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(familyPrefix+family, RecipePrefix+recipeID),
		UpdateExpression: aws.String("SET #h = :h"), ConditionExpression: aws.String("attribute_exists(sk)"),
		ExpressionAttributeNames: map[string]string{"#h": "hidden"}, ExpressionAttributeValues: vals})
	var missing *types.ConditionalCheckFailedException
	if errors.As(err, &missing) {
		return fmt.Errorf("recipe %s in %s: %w", recipeID, family, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("hide %s: %w", recipeID, err)
	}
	return nil
}

func (s *Store) List(ctx context.Context, family string) ([]Summary, error) {
	items, err := s.query(ctx, familyPrefix+family, RecipePrefix, true, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(items))
	for _, it := range items {
		var row struct {
			SK      string `dynamodbav:"sk"`
			Title   string `dynamodbav:"title"`
			Purpose string `dynamodbav:"purpose"`
			Hidden  bool   `dynamodbav:"hidden"`
		}
		if err := attributevalue.UnmarshalMap(it, &row); err != nil {
			return nil, fmt.Errorf("decode a recipe of %s: %w", family, err)
		}
		out = append(out, Summary{RecipeID: strings.TrimPrefix(row.SK, RecipePrefix), Title: row.Title, Purpose: row.Purpose, Hidden: row.Hidden})
	}
	return out, nil
}

func parseSuffix(sk, prefix string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(sk, prefix))
	return n
}

// StoredContracts reads every stored block version of a recipe in one query and answers the chain check from them.
func (s *Store) StoredContracts(ctx context.Context, recipeID string) (BlockContracts, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, BlockPrefix, true, 0)
	if err != nil {
		return nil, err
	}
	var blocks []BlockVersion
	if err := attributevalue.UnmarshalListOfMaps(items, &blocks); err != nil {
		return nil, err
	}
	stored := map[string]string{}
	for _, b := range blocks {
		stored[blockKey(b.Block, b.Version)] = b.Contract
	}
	return func(block string, n int) (string, error) {
		c, ok := stored[blockKey(block, n)]
		if !ok {
			return "", fmt.Errorf("%s/%s: %w", RecipePrefix+recipeID, blockKey(block, n), ErrNotFound)
		}
		return c, nil
	}, nil
}

func (s *Store) GetBlock(ctx context.Context, recipeID, block string, n int) (BlockVersion, error) {
	var b BlockVersion
	err := s.get(ctx, RecipePrefix+recipeID, blockKey(block, n), &b)
	return b, err
}
