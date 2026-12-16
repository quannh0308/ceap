//go:build smoke

package smoke

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestScheduledProgramGetsOneScheduleThatStartsARunAndLosesItWhenManual(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	datasetID := requireEnv(t, "CEAP_SMOKE_PAYSIM_DATASET")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api, schedules := signInAPI(ctx, t), scheduler.NewFromConfig(cfg)
	programID := "smoke-sched-" + time.Now().UTC().Format("200601021504")
	name := gap.ProgramScheduleName(stage, programID)
	t.Cleanup(func() {
		_, _ = schedules.DeleteSchedule(context.Background(), &scheduler.DeleteScheduleInput{Name: aws.String(name)})
		deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
	})
	installTemplateApp(ctx, t, "customer-value")
	spec, sql := draftScheduled(ctx, t, api, datasetID, programID)
	got, err := schedules.GetSchedule(ctx, &scheduler.GetScheduleInput{Name: aws.String(name)})
	if err != nil || aws.ToString(got.ScheduleExpression) != "cron(00 06 ? * MON *)" || !strings.HasSuffix(aws.ToString(got.Target.Arn), ":function:ceap-"+stage+"-api") {
		t.Fatalf("schedule %+v err %v", got, err)
	}
	t.Logf("schedule %s: %s %s, target %s, input %s", name, aws.ToString(got.ScheduleExpression), aws.ToString(got.ScheduleExpressionTimezone), aws.ToString(got.Target.Arn), aws.ToString(got.Target.Input))
	fireSchedule(ctx, t, lambdasvc.NewFromConfig(cfg), stage, aws.ToString(got.Target.Input))
	checkRunAwaitsApproval(ctx, t, dynamodb.NewFromConfig(cfg), stage, programID)
	if _, _, err := api.CreateProgram(ctx, strings.Replace(spec, "schedule: weekly(MON) 06:00", "schedule: manual", 1), sql); err != nil {
		t.Fatal(err)
	}
	_, err = schedules.GetSchedule(ctx, &scheduler.GetScheduleInput{Name: aws.String(name)})
	var missing *schedtypes.ResourceNotFoundException
	if !errors.As(err, &missing) {
		t.Fatalf("schedule after manual: err %v, want not found", err)
	}
}

func draftScheduled(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) (spec, sql string) {
	t.Helper()
	template := "customer-value"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 || !strings.Contains(draft.SpecYaml, "schedule: weekly(MON) 06:00") {
		t.Fatalf("draft = %+v, err %v", draft, err)
	}
	spec = strings.Replace(draft.SpecYaml, "program: customer-value", "program: "+programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	return spec, draft.GapsSql
}

func fireSchedule(ctx context.Context, t *testing.T, fn *lambdasvc.Client, stage, input string) {
	t.Helper()
	out, err := fn.Invoke(ctx, &lambdasvc.InvokeInput{FunctionName: aws.String("ceap-" + stage + "-api"), Payload: []byte(input)})
	if err != nil || out.FunctionError != nil {
		t.Fatalf("invoke the scheduled run: %v %s", err, out.Payload)
	}
}

func checkRunAwaitsApproval(ctx context.Context, t *testing.T, db *dynamodb.Client, stage, programID string) {
	t.Helper()
	out, err := db.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String("ceap-" + stage + "-state"), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :run)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "PROGRAM#" + programID}, ":run": &types.AttributeValueMemberS{Value: "RUN#"}},
	})
	if err != nil || len(out.Items) != 1 {
		t.Fatalf("runs %d err %v", len(out.Items), err)
	}
	status, _ := out.Items[0]["status"].(*types.AttributeValueMemberS)
	if status == nil || status.Value != "awaiting_approval" {
		t.Fatalf("run status %+v, want awaiting_approval (the first run of a version waits for a person)", out.Items[0]["status"])
	}
	t.Logf("scheduled run is %s", status.Value)
}
