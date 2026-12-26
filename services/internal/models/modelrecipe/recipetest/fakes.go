package recipetest

import (
	"context"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	"github.com/quannh0308/ceap/services/internal/platform/store/dynexpr"
)

type Item = map[string]types.AttributeValue

// errEmptyKeyValue is DynamoDB's refusal of an empty begins_with value on a key attribute.
var errEmptyKeyValue = errors.New("ValidationException: The AttributeValue for a key attribute cannot contain an empty string value. Key: sk")

type DB struct {
	mu    sync.Mutex
	Items map[string]Item
}

func NewDB() *DB { return &DB{Items: map[string]Item{}} }

func Str(av types.AttributeValue) string {
	switch v := av.(type) {
	case *types.AttributeValueMemberS:
		return v.Value
	case *types.AttributeValueMemberN:
		return v.Value
	}
	return ""
}

// filingFree is the recipe filer's claim condition: the last filing is finished and read other data versions, or it
// is unfinished and its lease ran out.
func filingFree(old, vals Item) bool {
	done, _ := old["done"].(*types.AttributeValueMemberBOOL)
	finished := done != nil && done.Value
	lease, _ := strconv.ParseInt(Str(old["leaseUntil"]), 10, 64)
	now, _ := strconv.ParseInt(Str(vals[":now"]), 10, 64)
	return (finished && Str(old["versions"]) != Str(vals[":v"])) || (!finished && lease < now)
}

func ID(k Item) string { return Str(k["pk"]) + "|" + Str(k["sk"]) }

func (f *DB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	old, exists := f.Items[ID(in.Item)]
	cond := aws.ToString(in.ConditionExpression)
	switch {
	case strings.Contains(cond, "leaseUntil < :now") && exists && !filingFree(old, in.ExpressionAttributeValues):
		return nil, &types.ConditionalCheckFailedException{}
	case cond == "#o = :o" && (!exists || Str(old["owner"]) != Str(in.ExpressionAttributeValues[":o"])):
		return nil, &types.ConditionalCheckFailedException{}
	case strings.Contains(cond, "leaseUntil < :now") || cond == "#o = :o":
	case strings.Contains(cond, "holder = :me") && exists:
		if Str(old["holder"]) != Str(in.ExpressionAttributeValues[":me"]) && Str(old["expiresAt"]) >= Str(in.ExpressionAttributeValues[":now"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	case strings.HasPrefix(cond, "attribute_not_exists") && exists:
		return nil, &types.ConditionalCheckFailedException{}
	case strings.HasPrefix(cond, "recipeVersion = :rv"):
		champ, _ := old["championModel"].(*types.AttributeValueMemberM)
		if !exists || Str(old["recipeVersion"]) != Str(in.ExpressionAttributeValues[":rv"]) || champ == nil ||
			Str(champ.Value["version"]) != Str(in.ExpressionAttributeValues[":mv"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	f.Items[ID(in.Item)] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (f *DB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &dynamodb.GetItemOutput{Item: f.Items[ID(in.Key)]}, nil
}

func (f *DB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pk, prefix := Str(in.ExpressionAttributeValues[":p"]), Str(in.ExpressionAttributeValues[":s"])
	if strings.Contains(aws.ToString(in.KeyConditionExpression), "begins_with") && prefix == "" {
		return nil, errEmptyKeyValue
	}
	var keys []string
	for k := range f.Items {
		if strings.HasPrefix(k, pk+"|"+prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if in.ScanIndexForward != nil && !*in.ScanIndexForward {
		sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	}
	if in.Limit != nil && int(*in.Limit) < len(keys) {
		keys = keys[:*in.Limit]
	}
	out := &dynamodb.QueryOutput{}
	for _, k := range keys {
		out.Items = append(out.Items, f.Items[k])
	}
	return out, nil
}

func (f *DB) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if err := dynexpr.Validate(in.UpdateExpression, in.ConditionExpression); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := ID(in.Key)
	it := f.Items[k]
	if !equalHolds(it, in) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	if it == nil {
		it = Item{"pk": in.Key["pk"], "sk": in.Key["sk"]}
	}
	for _, part := range strings.Split(strings.TrimPrefix(aws.ToString(in.UpdateExpression), "SET "), ",") {
		lhs, rhs, _ := strings.Cut(strings.TrimSpace(part), " = ")
		v := in.ExpressionAttributeValues[rhs]
		path := strings.Split(lhs, ".")
		for i, p := range path {
			if n, ok := in.ExpressionAttributeNames[p]; ok {
				path[i] = n
			}
		}
		if len(path) == 2 {
			m, _ := it[path[0]].(*types.AttributeValueMemberM)
			if m == nil {
				m = &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{}}
			}
			m.Value[path[1]] = v
			it[path[0]] = m
			continue
		}
		it[path[0]] = v
	}
	f.Items[k] = it
	return &dynamodb.UpdateItemOutput{}, nil
}

func (f *DB) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(aws.ToString(in.ConditionExpression), "holder = :me") {
		it := f.Items[ID(in.Key)]
		if it == nil || Str(it["holder"]) != Str(in.ExpressionAttributeValues[":me"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	delete(f.Items, ID(in.Key))
	return &dynamodb.DeleteItemOutput{}, nil
}

type S3 struct {
	mu      sync.Mutex
	Objects map[string]string
}

func (f *S3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(in.Body)
	if f.Objects == nil {
		f.Objects = map[string]string{}
	}
	f.Objects[aws.ToString(in.Key)] = string(b)
	return &s3.PutObjectOutput{}, nil
}

type Secrets struct{ Values map[string]string }

func (f *Secrets) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	if _, ok := f.Values[aws.ToString(in.Name)]; ok {
		return nil, &smtypes.ResourceExistsException{}
	}
	f.Values[aws.ToString(in.Name)] = aws.ToString(in.SecretString)
	return &secretsmanager.CreateSecretOutput{}, nil
}

func (f *Secrets) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	v, ok := f.Values[aws.ToString(in.SecretId)]
	if !ok {
		return nil, &smtypes.ResourceNotFoundException{}
	}
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(v)}, nil
}

func (f *S3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.Objects[aws.ToString(in.Key)]
	if !ok {
		return nil, &s3types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(v))}, nil
}

type Metrics struct {
	mu     sync.Mutex
	Data   []cwtypes.MetricDatum
	Alarms []string
}

func (m *Metrics) PutMetricData(_ context.Context, in *cloudwatch.PutMetricDataInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Data = append(m.Data, in.MetricData...)
	return &cloudwatch.PutMetricDataOutput{}, nil
}

func (m *Metrics) PutMetricAlarm(_ context.Context, in *cloudwatch.PutMetricAlarmInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricAlarmOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Alarms = append(m.Alarms, aws.ToString(in.AlarmName))
	return &cloudwatch.PutMetricAlarmOutput{}, nil
}

func (m *Metrics) Sum(name string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	total := 0.0
	for i := range m.Data {
		if aws.ToString(m.Data[i].MetricName) == name {
			total += aws.ToFloat64(m.Data[i].Value)
		}
	}
	return total
}

// equalHolds checks a plain "#name = :value" update condition against the stored item; other conditions pass.
func equalHolds(it Item, in *dynamodb.UpdateItemInput) bool {
	name, val, ok := strings.Cut(aws.ToString(in.ConditionExpression), " = ")
	if !ok || !strings.HasPrefix(name, "#") || strings.Contains(val, " ") {
		return true
	}
	return it != nil && Str(it[in.ExpressionAttributeNames[name]]) == Str(in.ExpressionAttributeValues[val])
}
