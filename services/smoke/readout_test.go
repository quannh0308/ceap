//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	outcomeDays  = 15
	replaySender = "replay@example.com"
)

func turnOnReplay(ctx context.Context, t *testing.T, db *dynamodb.Client, stage, programID string) {
	t.Helper()
	executors := store.NewExecutors(db, fmt.Sprintf("ceap-%s-state", stage))
	cfg, err := executors.GetExecutorConfig(ctx, programID, "ask")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Replay = store.Replay{Enabled: true, OrganicFactor: 0.1}
	if err := executors.PutExecutorConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
}

func runOutcomeJob(ctx context.Context, t *testing.T, jobs *glue.Client, job, programID, asOf string) {
	t.Helper()
	args := map[string]string{"--program": programID, "--as_of": asOf}
	started, err := jobs.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	for range 120 {
		out, err := jobs.GetJobRun(ctx, &glue.GetJobRunInput{JobName: aws.String(job), RunId: started.JobRunId})
		if err != nil {
			t.Fatal(err)
		}
		switch out.JobRun.JobRunState {
		case gluetypes.JobRunStateSucceeded:
			return
		case gluetypes.JobRunStateFailed, gluetypes.JobRunStateError, gluetypes.JobRunStateTimeout, gluetypes.JobRunStateStopped:
			t.Fatalf("job %s %s: %s", job, out.JobRun.JobRunState, aws.ToString(out.JobRun.ErrorMessage))
		}
		time.Sleep(15 * time.Second)
	}
	t.Fatalf("job %s did not finish", job)
}

func readReadout(ctx context.Context, t *testing.T, api *client.API, programID string, runDay time.Time) gen.Readout {
	t.Helper()
	day := gen.GetProgramReadoutParams{}
	from := runDay.AddDate(0, 0, -1)
	day.From, day.To = dateOf(from), dateOf(runDay)
	for range 20 {
		r, _, err := api.FetchReadout(ctx, programID, day)
		if err == nil {
			return r
		}
		time.Sleep(10 * time.Second)
	}
	t.Fatalf("no readout for %s", programID)
	return gen.Readout{}
}

func dateOf(t time.Time) *openapi_types.Date {
	return &openapi_types.Date{Time: t}
}

func TestReadoutOfCatalogFillAndReviewRequest(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC().Format("200601021504")
	ordersID, contactsID, reviewID := "smoke_orders_"+stamp, "smoke_contacts_"+stamp, "smoke-review-"+stamp
	confirmOrdersDataset(ctx, t, api, ordersID)
	if d := uploadFixture(ctx, t, api, contactsID, contactsFixture); d.Status != gen.READY {
		t.Fatalf("contacts = %+v, want READY", d)
	}
	createReviewRequest(ctx, t, api, ordersID, reviewID)
	storeEmail(ctx, t, api, reviewID, contactsID, replaySender)
	turnOnReplay(ctx, t, dynamodb.NewFromConfig(awsCfg), stage, reviewID)
	fillID := createCatalogFill(ctx, t, api, stamp)
	jobs := glue.NewFromConfig(awsCfg)
	for _, programID := range []string{reviewID, fillID} {
		run := startApprovedLiveRun(ctx, t, api, programID)
		runDay, err := time.Parse(time.DateOnly, run.RunDay)
		if err != nil || run.Status != "succeeded" {
			t.Fatalf("run = %+v, err %v", run, err)
		}
		asOf := runDay.AddDate(0, 0, outcomeDays).Format(time.DateOnly)
		runOutcomeJob(ctx, t, jobs, fmt.Sprintf("ceap-%s-replay", stage), programID, asOf)
		runOutcomeJob(ctx, t, jobs, fmt.Sprintf("ceap-%s-outcomes", stage), programID, asOf)
		checkReadout(t, readReadout(ctx, t, api, programID, runDay), programID == reviewID)
	}
}

func createCatalogFill(ctx context.Context, t *testing.T, api *client.API, stamp string) string {
	t.Helper()
	datasetID, programID := "smoke_fill_"+stamp, "smoke-fill-"+stamp
	confirmRetailDataset(ctx, t, api, datasetID)
	draft := draftFromTemplate(ctx, t, api, datasetID, programID)
	if _, _, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	return programID
}

func checkReadout(t *testing.T, r gen.Readout, review bool) {
	t.Helper()
	if review && (r.Status != "ok" || r.Uplift == nil || !r.Replayed || r.ReplayAuc == nil) {
		t.Fatalf("review request readout = %+v", r)
	}
	if !review && (r.Autofill == nil || r.Autofill.Checked == 0) {
		t.Fatalf("catalog fill readout = %+v", r)
	}
	t.Logf("%s: treated %d/%d, holdout %d/%d", r.ProgramId, r.Arms.Treated.Successes, r.Arms.Treated.Outcomes, r.Arms.Holdout.Successes, r.Arms.Holdout.Outcomes)
}
