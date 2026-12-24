package touch

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/smithy-go/middleware"
)

func TestEachCallNamesTheResourceItWorksOn(t *testing.T) {
	cases := []struct {
		service, op string
		in          any
		want        []Touch
	}{
		{"S3", "PutObject", &s3.PutObjectInput{Bucket: aws.String("art"), Key: aws.String("executions/r1/score/output.json")}, []Touch{{Service: "S3", Resource: "art", Write: true, Detail: "executions/"}}},
		{"S3", "GetObject", &s3.GetObjectInput{Bucket: aws.String("art"), Key: aws.String("snap.json")}, []Touch{{Service: "S3", Resource: "art"}}},
		{"DynamoDB", "Query", &dynamodb.QueryInput{TableName: aws.String("ceap-dev")}, []Touch{{Service: "DynamoDB", Resource: "ceap-dev"}}},
		{"DynamoDB", "BatchWriteItem", &dynamodb.BatchWriteItemInput{RequestItems: map[string][]types.WriteRequest{"t1": nil}}, []Touch{{Service: "DynamoDB", Resource: "t1", Write: true}}},
		{"Lambda", "Invoke", &lambda.InvokeInput{FunctionName: aws.String("arn:aws:lambda:r:1:function:ceap-dev-exec")}, []Touch{{Service: "Lambda", Resource: "ceap-dev-exec", Write: true}}},
		{"SNS", "Publish", &sns.PublishInput{TopicArn: aws.String("arn:aws:sns:r:1:alerts")}, []Touch{{Service: "SNS", Resource: "alerts", Write: true}}},
		{"Athena", "StartQueryExecution", &athena.StartQueryExecutionInput{QueryString: aws.String(`SELECT a FROM "ceap"."ds_orders" o JOIN zones z ON o.z = z.id`)},
			[]Touch{{Service: "Athena", Resource: "ds_orders"}, {Service: "Athena", Resource: "zones"}}},
		{"Athena", "StartQueryExecution", &athena.StartQueryExecutionInput{QueryString: aws.String(`WITH o AS (SELECT 1 FROM "t1"), l AS (SELECT 1 FROM o) SELECT * FROM l JOIN "t2" s ON true`),
			QueryExecutionContext: &athenatypes.QueryExecutionContext{Catalog: aws.String("s3tablescatalog/tb")}},
			[]Touch{{Service: "S3Tables", Resource: "t1", Detail: "table bucket tb, read with Athena"}, {Service: "S3Tables", Resource: "t2", Detail: "table bucket tb, read with Athena"}}},
		{"Athena", "GetQueryExecution", &athena.GetQueryExecutionInput{QueryExecutionId: aws.String("q")}, nil},
	}
	for _, c := range cases {
		got := touchesOf(c.service, c.op, c.in)
		if len(got) != len(c.want) {
			t.Fatalf("%s %s: %+v", c.service, c.op, got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s %s: %+v, want %+v", c.service, c.op, got[i], c.want[i])
			}
		}
	}
}

type failHTTP struct{}

func (failHTTP) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network in tests")
}

func TestTheMiddlewareRecordsARealClientCall(t *testing.T) {
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("a", "b", ""), HTTPClient: failHTTP{},
		APIOptions: []func(*middleware.Stack) error{Middleware}, RetryMaxAttempts: 1}
	ctx, r := Start(context.Background())
	_, _ = dynamodb.NewFromConfig(cfg).PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String("ceap-dev")})
	if got := r.List(); len(got) != 1 || got[0] != (Touch{Service: "DynamoDB", Resource: "ceap-dev", Write: true}) {
		t.Fatalf("%+v", got)
	}
}

func TestARecorderKeepsEachTouchOnceAndOnlyOnItsOwnContext(t *testing.T) {
	Add(context.Background(), Touch{Service: "S3", Resource: "x"})
	ctx, r := Start(context.Background())
	for range 3 {
		Add(ctx, Touch{Service: "S3", Resource: "x", Write: true})
	}
	for i := range MaxTouches + 5 {
		Add(ctx, Touch{Service: "DynamoDB", Resource: string(rune('a' + i%26)), Detail: string(rune('A' + i/26))})
	}
	if got := r.List(); len(got) != MaxTouches || got[0] != (Touch{Service: "S3", Resource: "x", Write: true}) {
		t.Fatalf("%d %+v", len(got), got[0])
	}
}
