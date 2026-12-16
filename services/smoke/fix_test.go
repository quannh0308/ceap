//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	ceapapi "github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	taxiRunDay    = "2026-01-14"
	taxiMissing   = "2026-01-10"
	taxiDays      = 14
	routeWaitStep = 15 * time.Second
	taxiLanding   = "taxi/taxi_trips.csv"
)

var taxiFixture = filepath.Join("..", "..", "fixtures", "taxi_trips.csv")

func uploadTaxiFixture(ctx context.Context, t *testing.T, cfg aws.Config, stage string) {
	t.Helper()
	bucket := readStackOutput(ctx, t, cloudformation.NewFromConfig(cfg), "ceap-"+stage+"-foundation", "LandingBucket")
	file, err := os.Open(taxiFixture)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	put := &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(taxiLanding), Body: file}
	if _, err := s3.NewFromConfig(cfg).PutObject(ctx, put); err != nil {
		t.Fatalf("upload %s to %s/%s: %v", taxiFixture, bucket, taxiLanding, err)
	}
}

func loadTaxiDays(ctx context.Context, t *testing.T, cfg aws.Config, stage string) {
	t.Helper()
	uploadTaxiFixture(ctx, t, cfg, stage)
	jobs := glue.NewFromConfig(cfg)
	job := fmt.Sprintf("ceap-%s-taxi-load", stage)
	for d := 1; d <= taxiDays; d++ {
		day := fmt.Sprintf("2026-01-%02d", d)
		started, err := jobs.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: map[string]string{"--partition_day": day}})
		if err != nil {
			t.Fatal(err)
		}
		waitForJobRun(ctx, t, jobs, job, aws.ToString(started.JobRunId))
	}
}

func waitForJobRun(ctx context.Context, t *testing.T, jobs *glue.Client, job, runID string) {
	t.Helper()
	for range 120 {
		out, err := jobs.GetJobRun(ctx, &glue.GetJobRunInput{JobName: aws.String(job), RunId: aws.String(runID)})
		if err != nil {
			t.Fatal(err)
		}
		switch state := string(out.JobRun.JobRunState); state {
		case "SUCCEEDED":
			return
		case "FAILED", "ERROR", "TIMEOUT", "STOPPED":
			t.Fatalf("job %s run %s %s: %s", job, runID, state, aws.ToString(out.JobRun.ErrorMessage))
		}
		time.Sleep(routeWaitStep)
	}
	t.Fatalf("job %s run %s did not finish", job, runID)
}

func createDataFix(ctx context.Context, t *testing.T, api *client.API, programID string, keep func(line string) bool) {
	t.Helper()
	installTemplateApp(ctx, t, "data-fix")
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gaps, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/gaps.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(spec), "program: data-fix", "program: "+programID, 1)
	if keep != nil {
		text = filterActions(text, keep)
	}
	if _, _, err := api.CreateProgram(ctx, text, string(gaps)); err != nil {
		t.Fatal(err)
	}
}

func filterActions(spec string, keep func(block string) bool) string {
	head, rest, _ := strings.Cut(spec, "actions:\n")
	actions, tail, _ := strings.Cut(rest, "arbitration:")
	var kept []string
	for _, block := range strings.Split(actions, "  - ")[1:] {
		if keep(block) {
			kept = append(kept, "  - "+block)
		}
	}
	return head + "actions:\n" + strings.Join(kept, "") + "arbitration:" + tail
}

func startTaxiRun(ctx context.Context, t *testing.T, api *client.API, programID string) gen.Run {
	t.Helper()
	day := taxiRunDay
	started, err := api.StartRun(ctx, programID, gen.PreviewRequest{RunDay: &day})
	if err != nil || started.Status != "awaiting_approval" {
		t.Fatalf("started = %+v, err %v", started, err)
	}
	if _, err := api.ApproveRun(ctx, started.RunId, "approve"); err != nil {
		t.Fatal(err)
	}
	return waitForPreview(ctx, t, api, started.RunId)
}

func TestDataFixRerunsTheMissingPartition(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loadTaxiDays(ctx, t, cfg, stage)
	api := signInAPI(ctx, t)
	programID := fmt.Sprintf("data-fix-smoke-%d", time.Now().Unix())
	createDataFix(ctx, t, api, programID, func(b string) bool { return strings.HasPrefix(b, "kind: fix") })
	job := fmt.Sprintf("ceap-%s-taxi-load", stage)
	connected, err := api.ConnectAsk(ctx, programID, gen.ExecutorConfigRequest{Fix: &gen.FixConfigRequest{Job: job}})
	if err != nil || connected.Fix == nil || !connected.Fix.Enabled {
		t.Fatalf("fix = %+v, err %v", connected.Fix, err)
	}
	startTaxiRun(ctx, t, api, programID)
	attempts := store.NewFixes(dynamodb.NewFromConfig(cfg), fmt.Sprintf("ceap-%s-state", stage))
	for deadline := time.Now().Add(30 * time.Minute); time.Now().Before(deadline); time.Sleep(routeWaitStep) {
		latest, found, err := attempts.LatestAttempt(ctx, programID, taxiMissing)
		if err != nil {
			t.Fatal(err)
		}
		if found && latest.State == store.FixSucceeded {
			return
		}
		if found && latest.State == store.FixFailed {
			t.Fatalf("attempt %+v failed", latest)
		}
	}
	t.Fatalf("no succeeded rerun of %s", taxiMissing)
}

func readRouteSecret(ctx context.Context, t *testing.T, secrets *secretsmanager.Client, stage string) string {
	t.Helper()
	value, err := (&ask.SecretStore{Client: secrets}).GetSecret(ctx, route.SecretName(stage, "data-fix"))
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}

func countWebhooks(ctx context.Context, t *testing.T, objects *s3.Client, bucket string, parts ...string) int {
	t.Helper()
	out, err := objects.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(ceapapi.SmokeWebhooksPath)})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, o := range out.Contents {
		body, err := objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: o.Key})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(body.Body)
		body.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if containsAll(string(raw), parts) {
			n++
		}
	}
	return n
}

func containsAll(text string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(text, p) {
			return false
		}
	}
	return true
}

func readStackOutput(ctx context.Context, t *testing.T, stacks *cloudformation.Client, stack, key string) string {
	t.Helper()
	out, err := stacks.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stack)})
	if err != nil || len(out.Stacks) == 0 {
		t.Fatalf("describe %s: %v", stack, err)
	}
	for _, o := range out.Stacks[0].Outputs {
		if aws.ToString(o.OutputKey) == key {
			return aws.ToString(o.OutputValue)
		}
	}
	t.Fatalf("stack %s has no output %s", stack, key)
	return ""
}

func TestDataFixRoutesAGapOnceWithItsRowCounts(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	loadTaxiDays(ctx, t, cfg, stage)
	stacks := cloudformation.NewFromConfig(cfg)
	bucket := readStackOutput(ctx, t, stacks, "ceap-"+stage+"-foundation", "ArtifactsBucket")
	apiURL := readStackOutput(ctx, t, stacks, "ceap-"+stage+"-control", "ApiUrl")
	sdk := signInAPI(ctx, t)
	programID := fmt.Sprintf("data-route-smoke-%d", time.Now().Unix())
	createDataFix(ctx, t, sdk, programID, func(b string) bool { return strings.HasPrefix(b, "kind: route") })
	url, secret, tools := apiURL+ceapapi.TestWebhookPath, readRouteSecret(ctx, t, secretsmanager.NewFromConfig(cfg), stage), []string{}
	req := gen.RouteConfigRequest{Mode: gen.RouteConfigRequestMode(route.ModeWebhook), Url: &url, Secret: &secret, AllowedTools: &tools}
	connected, err := sdk.ConnectAsk(ctx, programID, gen.ExecutorConfigRequest{Route: &req})
	if err != nil || connected.Route == nil || !connected.Route.Enabled {
		t.Fatalf("route = %+v, err %v", connected.Route, err)
	}
	startTaxiRun(ctx, t, sdk, programID)
	objects := s3.NewFromConfig(cfg)
	for deadline := time.Now().Add(10 * time.Minute); time.Now().Before(deadline); time.Sleep(routeWaitStep) {
		if countWebhooks(ctx, t, objects, bucket, programID, taxiMissing, `"reason":"missing"`, `"expectedRows"`) == 1 {
			return
		}
	}
	t.Fatalf("no single webhook for %s with its row counts", taxiMissing)
}
