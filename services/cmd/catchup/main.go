// Command catchup is the daily pass that runs the understand-with-models machine on story versions whose cube was
// built before the machine existed, or whose run never happened, newest first and one at a time.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/finders"
)

const runPrefix = "MODELRUN#"

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// Env is the configuration the infra construct sets.
type Env struct {
	Table, API, Machine, Ingest string
	StageUSD                    float64
}

func readEnv(getenv func(string) string) (Env, error) {
	e := Env{Table: getenv("CEAP_TABLE_NAME"), API: getenv("CEAP_API_FUNCTION"), Machine: getenv("CEAP_UNDERSTAND_MACHINE"),
		Ingest: getenv("CEAP_INGEST_MACHINE"), StageUSD: org.ReadStageGlueUSD(getenv)}
	if e.Table == "" || e.API == "" || e.Machine == "" || e.Ingest == "" || e.StageUSD == 0 {
		return Env{}, fmt.Errorf("CEAP_TABLE_NAME, CEAP_API_FUNCTION, CEAP_UNDERSTAND_MACHINE, CEAP_INGEST_MACHINE and a positive CEAP_DATA_JOBS_USD are required")
	}
	return e, nil
}

// Clients are the AWS calls the catch-up makes.
type Clients struct {
	Lambda  lambdaAPI
	Machine sfnAPI
	Budgets org.BudgetStore
	Now     func() time.Time
	Query   func(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type lambdaAPI interface {
	Invoke(context.Context, *awslambda.InvokeInput, ...func(*awslambda.Options)) (*awslambda.InvokeOutput, error)
}

type sfnAPI interface {
	ListExecutions(context.Context, *sfn.ListExecutionsInput, ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error)
	StartExecution(context.Context, *sfn.StartExecutionInput, ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

func buildDeps(e Env, c Clients) Deps {
	return Deps{
		Candidates: func(ctx context.Context) ([]finders.Candidate, error) { return candidates(ctx, c, e.API) },
		HasRuns: func(ctx context.Context, id string, v int, since string) (bool, error) {
			return hasRuns(ctx, c, e.Table, id, v, since)
		},
		Running:    func(ctx context.Context, self string) (bool, error) { return running(ctx, c.Machine, e.Machine, self) },
		Ingesting:  func(ctx context.Context) (bool, error) { return running(ctx, c.Machine, e.Ingest, "") },
		BudgetLeft: func(ctx context.Context) (float64, error) { return budgetLeft(ctx, c, e.StageUSD) },
		Start: func(ctx context.Context, cand finders.Candidate) (string, error) {
			return start(ctx, c, e.Machine, cand)
		},
	}
}

func candidates(ctx context.Context, c Clients, fn string) ([]finders.Candidate, error) {
	payload, err := json.Marshal(map[string]string{finders.CandidatesEvent: "catch-up"})
	if err != nil {
		return nil, err
	}
	out, err := c.Lambda.Invoke(ctx, &awslambda.InvokeInput{FunctionName: aws.String(fn), Payload: payload})
	if err != nil {
		return nil, err
	}
	if out.FunctionError != nil {
		return nil, fmt.Errorf("the API function failed: %s", out.Payload)
	}
	var all []finders.Candidate
	if err := json.Unmarshal(out.Payload, &all); err != nil {
		return nil, fmt.Errorf("decode the story versions: %w", err)
	}
	return all, nil
}

// hasRuns says whether the version has a model run record written at or after since, the time its cube was built;
// an empty since counts every record.
func hasRuns(ctx context.Context, c Clients, table, id string, version int, since string) (bool, error) {
	in := &dynamodb.QueryInput{
		TableName:              aws.String(table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :sk)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: runPrefix + id},
			":sk": &types.AttributeValueMemberS{Value: fmt.Sprintf("VERSION#%06d#", version)},
		},
		ProjectionExpression: aws.String("pk"),
	}
	if since != "" {
		in.FilterExpression = aws.String("#at >= :since")
		in.ExpressionAttributeNames = map[string]string{"#at": "at"}
		in.ExpressionAttributeValues[":since"] = &types.AttributeValueMemberS{Value: since}
	}
	for {
		out, err := c.Query(ctx, in)
		if err != nil {
			return false, fmt.Errorf("read the model runs of %s: %w", id, err)
		}
		if out.Count > 0 {
			return true, nil
		}
		if len(out.LastEvaluatedKey) == 0 {
			return false, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func running(ctx context.Context, m sfnAPI, machine, except string) (bool, error) {
	out, err := m.ListExecutions(ctx, &sfn.ListExecutionsInput{StateMachineArn: aws.String(machine), StatusFilter: sfntypes.ExecutionStatusRunning, MaxResults: 10})
	if err != nil {
		return false, fmt.Errorf("list the running executions of %s: %w", machine, err)
	}
	for _, x := range out.Executions {
		if aws.ToString(x.ExecutionArn) != except {
			return true, nil
		}
	}
	return false, nil
}

func budgetLeft(ctx context.Context, c Clients, stageUSD float64) (float64, error) {
	b, err := c.Budgets.ReadBudgets(ctx, []string{org.RootUnit}, org.KindGlue, c.Now().UTC().Format(org.MonthLayout))
	if err != nil {
		return 0, fmt.Errorf("read the data jobs budget: %w", err)
	}
	used := b[org.RootUnit]
	return stageUSD - used.Spent - used.Reserved, nil
}

func start(ctx context.Context, c Clients, machine string, cand finders.Candidate) (string, error) {
	input, err := json.Marshal(map[string]any{
		"detail":  map[string]any{"dataset": cand.Dataset, "version": cand.Version, "family": cand.Family, "cubeRunId": ""},
		"catchUp": true,
	})
	if err != nil {
		return "", err
	}
	out, err := c.Machine.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(machine), Name: aws.String(runName(cand, c.Now())), Input: aws.String(string(input))})
	var exists *sfntypes.ExecutionAlreadyExists
	if errors.As(err, &exists) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("start the model run of %s: %w", cand.Dataset, err)
	}
	return aws.ToString(out.ExecutionArn), nil
}

// runName names the run by version and cube build, so two passes that pick the same version at once start one
// execution: Step Functions returns the running one for the same name and input. A version with no cube time is
// named by the clock.
func runName(cand finders.Candidate, now time.Time) string {
	stamp := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, cand.CubeAt)
	if stamp == "" {
		stamp = strconv.FormatInt(now.Unix(), 10)
	}
	return fmt.Sprintf("catchup-%.40s-v%d-%.14s", unsafeName.ReplaceAllString(cand.Dataset, "-"), cand.Version, stamp)
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	env, err := readEnv(os.Getenv)
	if err != nil {
		log.Fatalf("start catch-up: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start catch-up: %v", err)
	}
	db := dynamodb.NewFromConfig(awsCfg)
	clients := Clients{Lambda: awslambda.NewFromConfig(awsCfg), Machine: sfn.NewFromConfig(awsCfg), Budgets: store.NewOrgs(db, env.Table), Now: time.Now, Query: db.Query}
	lambda.Start(buildDeps(env, clients).Run)
}
