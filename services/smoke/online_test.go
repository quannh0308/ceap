//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	onlineProgram = "review-request"
	onlineCalls   = 25
	maxOnlineP95  = 300 * time.Millisecond
)

func TestOnlineShadowScoresAgreeWithBatch(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := signInAPI(ctx, t)
	serveOnline(ctx, t, api)
	jobs, db, table := glue.NewFromConfig(awsCfg), dynamodb.NewFromConfig(awsCfg), "ceap-"+stage+"-state"
	runScoreJob(ctx, t, jobs, stage, false)
	scoreSubjects(ctx, t, api, listFeatureSubjects(ctx, t, db, table))
	runScoreJob(ctx, t, jobs, stage, true)
	day := time.Now().UTC().Format(time.DateOnly)
	agreement := readItem(ctx, t, db, table, "AGREEMENT#"+onlineProgram, "DAY#"+day)
	t.Logf("agreement %v", agreement)
	if agreement["leaveShadow"] != true {
		t.Fatalf("online and batch scores do not agree: %v", agreement)
	}
	t.Logf("drift %v", readItem(ctx, t, db, table, "DRIFT#"+onlineProgram, "WEEK#"+day))
}

func serveOnline(ctx context.Context, t *testing.T, api *client.API) {
	t.Helper()
	v, err := api.FetchProgram(ctx, onlineProgram, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(v.SpecYaml, "serving: online") {
		return
	}
	spec := strings.Replace(v.SpecYaml, "  model: response-propensity", "  model: response-propensity\n  serving: online", 1)
	if _, _, err := api.CreateProgram(ctx, spec, v.GapsSql); err != nil {
		t.Fatal(err)
	}
}

func runScoreJob(ctx context.Context, t *testing.T, jobs *glue.Client, stage string, drift bool) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join("..", "..", "apps", onlineProgram, "template", "features.sql"))
	if err != nil {
		t.Fatal(err)
	}
	programs, _ := json.Marshal([]map[string]string{{
		"program": onlineProgram, "model": "response-propensity", "dataset": "olist_orders", "serving": "online",
		"featuresSql": strings.ReplaceAll(string(sql), "{{subject}}", "order_id"),
	}})
	args := map[string]string{"--programs_json": string(programs)}
	if drift {
		args["--drift"] = "true"
	}
	job := "ceap-" + stage + "-score"
	started, err := jobs.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	waitForJobRun(ctx, t, jobs, job, aws.ToString(started.JobRunId))
}

func listFeatureSubjects(ctx context.Context, t *testing.T, db *dynamodb.Client, table string) []string {
	t.Helper()
	out, err := db.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String(table), KeyConditionExpression: aws.String("pk = :pk"), Limit: aws.Int32(onlineCalls),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "FEATURES#" + onlineProgram}},
	})
	if err != nil || len(out.Items) == 0 {
		t.Fatalf("feature rows: %d, err %v", len(out.Items), err)
	}
	subjects := make([]string, 0, len(out.Items))
	for _, item := range out.Items {
		subjects = append(subjects, strings.TrimPrefix(item["sk"].(*types.AttributeValueMemberS).Value, "SUBJECT#"))
	}
	return subjects
}

func scoreSubjects(ctx context.Context, t *testing.T, api *client.API, subjects []string) {
	t.Helper()
	took := make([]time.Duration, 0, len(subjects))
	for _, s := range subjects {
		start := time.Now()
		got, err := api.ScoreRecord(ctx, onlineProgram, gen.ScoreRequest{Subject: s})
		if err != nil || !got.Shadow || got.ColdSubject {
			t.Fatalf("score %s = %+v, err %v", s, got, err)
		}
		took = append(took, time.Since(start))
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	p95 := took[len(took)*95/100]
	t.Logf("online score p95 %v over %d calls (round trip through the API)", p95, len(took))
	if p95 > maxOnlineP95 {
		t.Fatalf("p95 %v over %v", p95, maxOnlineP95)
	}
}

func readItem(ctx context.Context, t *testing.T, db *dynamodb.Client, table, pk, sk string) map[string]any {
	t.Helper()
	out, err := db.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk},
	}})
	if err != nil || out.Item == nil {
		t.Fatalf("item %s/%s: %v", pk, sk, err)
	}
	m := map[string]any{}
	for k, v := range out.Item {
		switch x := v.(type) {
		case *types.AttributeValueMemberN:
			m[k] = x.Value
		case *types.AttributeValueMemberBOOL:
			m[k] = x.Value
		default:
			m[k] = v
		}
	}
	return m
}

func TestOnlineDriftAndCostReachTheGUI(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	board, err := api.FetchCandidates(ctx, onlineProgram)
	if err != nil || board.Drift == nil || len(board.Drift.Features) == 0 {
		t.Fatalf("drift %+v err %v", board.Drift, err)
	}
	t.Logf("drift week %s features %+v", board.Drift.Week, board.Drift.Features)
	started, err := api.StartPreview(ctx, onlineProgram, gen.PreviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run := waitForPreview(ctx, t, api, started.RunId)
	if run.Preview == nil || run.Preview.Cost.Online == nil {
		t.Fatalf("run %s preview %+v error %+v", run.RunId, run.Preview, run.Error)
	}
	t.Logf("run %s online cost %+v", run.RunId, *run.Preview.Cost.Online)
}
