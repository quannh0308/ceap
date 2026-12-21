package modelrecipe

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

type item = map[string]types.AttributeValue

type fakeDB struct {
	mu     sync.Mutex
	items  map[string]item
	puts   int
	failOn string
}

func newFakeDB() *fakeDB { return &fakeDB{items: map[string]item{}} }

func avStr(av types.AttributeValue) string {
	switch v := av.(type) {
	case *types.AttributeValueMemberS:
		return v.Value
	case *types.AttributeValueMemberN:
		return v.Value
	}
	return ""
}

func id(k item) string { return avStr(k["pk"]) + "|" + avStr(k["sk"]) }

func (f *fakeDB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOn != "" && strings.HasPrefix(avStr(in.Item["sk"]), f.failOn) {
		return nil, errors.New("injected failure")
	}
	old, exists := f.items[id(in.Item)]
	cond := aws.ToString(in.ConditionExpression)
	switch {
	case strings.Contains(cond, "holder = :me") && exists:
		if avStr(old["holder"]) != avStr(in.ExpressionAttributeValues[":me"]) && avStr(old["expiresAt"]) >= avStr(in.ExpressionAttributeValues[":now"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	case strings.HasPrefix(cond, "attribute_not_exists") && exists:
		return nil, &types.ConditionalCheckFailedException{}
	case strings.HasPrefix(cond, "recipeVersion = :rv"):
		champ, _ := old["championModel"].(*types.AttributeValueMemberM)
		if !exists || avStr(old["recipeVersion"]) != avStr(in.ExpressionAttributeValues[":rv"]) || champ == nil ||
			avStr(champ.Value["version"]) != avStr(in.ExpressionAttributeValues[":mv"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	f.items[id(in.Item)] = in.Item
	f.puts++
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &dynamodb.GetItemOutput{Item: f.items[id(in.Key)]}, nil
}

func (f *fakeDB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pk, prefix := avStr(in.ExpressionAttributeValues[":p"]), avStr(in.ExpressionAttributeValues[":s"])
	var keys []string
	for k := range f.items {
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
		out.Items = append(out.Items, f.items[k])
	}
	return out, nil
}

func (f *fakeDB) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := id(in.Key)
	it := f.items[k]
	if it == nil {
		it = item{"pk": in.Key["pk"], "sk": in.Key["sk"]}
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
	f.items[k] = it
	return &dynamodb.UpdateItemOutput{}, nil
}

func (f *fakeDB) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if strings.HasPrefix(aws.ToString(in.ConditionExpression), "holder = :me") {
		it := f.items[id(in.Key)]
		if it == nil || avStr(it["holder"]) != avStr(in.ExpressionAttributeValues[":me"]) {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	delete(f.items, id(in.Key))
	return &dynamodb.DeleteItemOutput{}, nil
}

type fakeS3 struct {
	mu      sync.Mutex
	objects map[string]string
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(in.Body)
	if f.objects == nil {
		f.objects = map[string]string{}
	}
	f.objects[aws.ToString(in.Key)] = string(b)
	return &s3.PutObjectOutput{}, nil
}

type fakeSecrets struct{ values map[string]string }

func (f *fakeSecrets) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	if _, ok := f.values[aws.ToString(in.Name)]; ok {
		return nil, &smtypes.ResourceExistsException{}
	}
	f.values[aws.ToString(in.Name)] = aws.ToString(in.SecretString)
	return &secretsmanager.CreateSecretOutput{}, nil
}

func (f *fakeSecrets) GetSecretValue(_ context.Context, in *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	v, ok := f.values[aws.ToString(in.SecretId)]
	if !ok {
		return nil, &smtypes.ResourceNotFoundException{}
	}
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(v)}, nil
}
