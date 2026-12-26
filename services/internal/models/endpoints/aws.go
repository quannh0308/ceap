package endpoints

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// RecordSK is the sort key of a recipe's endpoint record, beside its LIVE pointer.
const RecordSK = "ENDPOINT"

// rootUnit is the budget unit of a family with no owner.
const rootUnit = "u_root"

// DynamoAPI is the part of DynamoDB the endpoint state uses.
type DynamoAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Scan(ctx context.Context, in *dynamodb.ScanInput, opts ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

// DynamoState keeps endpoint records in the state table.
type DynamoState struct {
	DB    DynamoAPI
	Table string
}

func (d DynamoState) key(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}
}

func (d DynamoState) Get(ctx context.Context, recipeID string) (Record, error) {
	var r Record
	out, err := d.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(d.Table), Key: d.key(mr.RecipePrefix+recipeID, RecordSK)})
	if err != nil || out.Item == nil {
		return r, err
	}
	err = attributevalue.UnmarshalMap(out.Item, &r)
	return r, err
}

func (d DynamoState) Put(ctx context.Context, r Record) error {
	item, err := attributevalue.MarshalMap(r)
	if err != nil {
		return err
	}
	for k, v := range d.key(mr.RecipePrefix+r.RecipeID, RecordSK) {
		item[k] = v
	}
	_, err = d.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(d.Table), Item: item})
	return err
}

// LiveRecipes lists every recipe with a LIVE pointer whose champion is a model, from one filtered scan.
func (d DynamoState) LiveRecipes(ctx context.Context) ([]string, error) {
	var ids []string
	var start map[string]types.AttributeValue
	for {
		out, err := d.DB.Scan(ctx, &dynamodb.ScanInput{TableName: aws.String(d.Table), ExclusiveStartKey: start,
			FilterExpression: aws.String("sk = :live AND begins_with(pk, :recipe) AND championModel.version > :zero"), ProjectionExpression: aws.String("pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":live": &types.AttributeValueMemberS{Value: mr.LiveKey},
				":recipe": &types.AttributeValueMemberS{Value: mr.RecipePrefix}, ":zero": &types.AttributeValueMemberN{Value: "0"}}})
		if err != nil {
			return nil, fmt.Errorf("list live recipes: %w", err)
		}
		for _, it := range out.Items {
			if pk, ok := it["pk"].(*types.AttributeValueMemberS); ok {
				ids = append(ids, strings.TrimPrefix(pk.Value, mr.RecipePrefix))
			}
		}
		if out.LastEvaluatedKey == nil {
			return ids, nil
		}
		start = out.LastEvaluatedKey
	}
}

func (d DynamoState) OwnerUnit(ctx context.Context, family string) (string, error) {
	if family == "" {
		return rootUnit, nil
	}
	out, err := d.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(d.Table), Key: d.key("DATASET#"+family, "OWNER")})
	if err != nil {
		return "", fmt.Errorf("read the owner of %s: %w", family, err)
	}
	if u, ok := out.Item["unit"].(*types.AttributeValueMemberS); ok && u.Value != "" {
		return u.Value, nil
	}
	return rootUnit, nil
}

// Invoker calls one Lambda function; *lambda.Client is one.
type Invoker interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

// LambdaGate reserves endpoint hours through the stage's gate function, under the endpoint budget kind.
type LambdaGate struct {
	Client   Invoker
	Function string
}

type gateRecord struct {
	PK string `json:"pk"`
	SK string `json:"sk"`
}

func (g LambdaGate) call(ctx context.Context, body map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	out, err := g.Client.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(g.Function), Payload: raw})
	if err != nil {
		return nil, fmt.Errorf("call the gate: %w", err)
	}
	if out.FunctionError != nil {
		var e struct {
			Type    string `json:"errorType"`
			Message string `json:"errorMessage"`
		}
		_ = json.Unmarshal(out.Payload, &e)
		if e.Type == "BudgetRefused" {
			return nil, &Refused{Message: e.Message}
		}
		return nil, fmt.Errorf("the gate failed: %s", out.Payload)
	}
	got := map[string]any{}
	err = json.Unmarshal(out.Payload, &got)
	return got, err
}

func (g LambdaGate) Reserve(ctx context.Context, unit, step string, usd float64, minutes int, recipeID string) (string, error) {
	got, err := g.call(ctx, map[string]any{"op": "reserve", "unit": unit, "step": step, "usd": usd, "timeoutMinutes": minutes, "kind": org.KindEndpoint,
		"record": gateRecord{PK: mr.RecipePrefix + recipeID, SK: RecordSK + "#COST"}})
	if err != nil {
		return "", err
	}
	id, _ := got["reservation"].(string)
	if id == "" {
		return "", fmt.Errorf("the gate gave no reservation for %s", step)
	}
	return id, nil
}

func (g LambdaGate) Settle(ctx context.Context, reservation string, usd float64, step, recipeID string) error {
	_, err := g.call(ctx, map[string]any{"op": "settle", "reservation": reservation, "cost": usd, "step": step,
		"record": gateRecord{PK: mr.RecipePrefix + recipeID, SK: RecordSK + "#COST"}})
	return err
}

// QuotaAPI lists service quotas; *servicequotas.Client is one.
type QuotaAPI interface {
	ListServiceQuotas(ctx context.Context, in *servicequotas.ListServiceQuotasInput, opts ...func(*servicequotas.Options)) (*servicequotas.ListServiceQuotasOutput, error)
}

// ServiceQuotas reads the account's endpoint quota of an instance type by its name, once per instance type.
type ServiceQuotas struct {
	Client QuotaAPI
	read   map[string]int
}

func (q *ServiceQuotas) EndpointQuota(ctx context.Context, instance string) (int, error) {
	if n, ok := q.read[instance]; ok {
		return n, nil
	}
	n, err := q.find(ctx, instance)
	if err == nil {
		if q.read == nil {
			q.read = map[string]int{}
		}
		q.read[instance] = n
	}
	return n, err
}

func (q *ServiceQuotas) find(ctx context.Context, instance string) (int, error) {
	want := instance + " for endpoint usage"
	var token *string
	for {
		out, err := q.Client.ListServiceQuotas(ctx, &servicequotas.ListServiceQuotasInput{ServiceCode: aws.String("sagemaker"), NextToken: token})
		if err != nil {
			return 0, fmt.Errorf("read the SageMaker quotas: %w", err)
		}
		for i := range out.Quotas {
			if sq := &out.Quotas[i]; aws.ToString(sq.QuotaName) == want && sq.Value != nil {
				return int(*sq.Value), nil
			}
		}
		if out.NextToken == nil {
			return 0, fmt.Errorf("no quota named %q", want)
		}
		token = out.NextToken
	}
}
