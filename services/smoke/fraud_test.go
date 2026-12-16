//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	fraudModel   = "fraud-risk"
	checkCalls   = 40
	maxCheckP95  = 300 * time.Millisecond
	heldReleased = "released"
)

var paysimFixture = filepath.Join("..", "..", "fixtures", "paysim.csv")

func buildFraudPayment(step int) gen.Payment {
	return gen.Payment{
		TransactionId: fmt.Sprintf("T-smoke-%d", step), NameOrig: fmt.Sprintf("C-smoke-%d", step), Type: gen.TRANSFER,
		Amount: 27124.53, OldbalanceOrg: 71257.87, NewbalanceOrig: 0, OldbalanceDest: 119060.35, NewbalanceDest: 146184.88, Step: step,
	}
}

func createFraudCheck(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) {
	t.Helper()
	if d := uploadFixture(ctx, t, api, datasetID, paysimFixture); d.Status != gen.READY {
		t.Fatalf("dataset = %+v, want READY", d)
	}
	d := waitForSchema(ctx, t, api, datasetID)
	if _, err := api.ConfirmSchema(ctx, datasetID, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{"name_orig"}, TimeColumn: "step",
		PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	}); err != nil {
		t.Fatal(err)
	}
	installTemplateApp(ctx, t, "fraud-check")
	template := "fraud-check"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 {
		t.Fatalf("draft = %+v, err %v", draft, err)
	}
	spec := strings.Replace(draft.SpecYaml, "program: fraud-check", "program: "+programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
}

func waitForChampion(ctx context.Context, t *testing.T, api *client.API) {
	t.Helper()
	if _, err := api.StartTraining(ctx, fraudModel); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(25 * time.Minute); time.Now().Before(deadline); time.Sleep(30 * time.Second) {
		if m, err := api.FetchModel(ctx, fraudModel); err == nil && m.Champion != nil {
			return
		}
	}
	t.Fatalf("no %s champion within 25 minutes", fraudModel)
}

func checkMany(ctx context.Context, t *testing.T, api *client.API, programID string) (gen.CheckDecision, time.Duration) {
	t.Helper()
	var held gen.CheckDecision
	took := make([]time.Duration, 0, checkCalls)
	for i := range checkCalls {
		start := time.Now()
		d, err := api.CheckPayment(ctx, programID, buildFraudPayment(i+1))
		took = append(took, time.Since(start))
		if err != nil {
			t.Fatal(err)
		}
		if d.Decision == gen.Hold && held.ActionId == nil {
			held = d
		}
	}
	slices.Sort(took)
	return held, took[len(took)*95/100-1]
}

func confirmHold(ctx context.Context, t *testing.T, api *client.API, runID, actionID string) {
	t.Helper()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	key, err := (&ask.SecretStore{Client: secretsmanager.NewFromConfig(cfg)}).GetSecret(ctx, fmt.Sprintf("ceap/%s/answer-token-key", stage))
	if err != nil {
		t.Fatal(err)
	}
	answer := "confirm"
	token := result.SignToken(key, runID, actionID, time.Now().Add(result.TokenTTL))
	if _, err := api.PostResult(ctx, gen.ResultSubmission{Token: token, Kind: gen.Answer, Answer: &answer}); err != nil {
		t.Fatal(err)
	}
	actions := store.NewActions(dynamodb.NewFromConfig(cfg), fmt.Sprintf("ceap-%s-state", stage))
	if a, err := actions.GetAction(ctx, runID, actionID); err != nil || a.Status != heldReleased {
		t.Fatalf("action %+v, err %v", a, err)
	}
}

func TestFraudCheckHoldsAKnownFraudAndReleasesItOnConfirm(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	programID := "smoke-fraud-" + stamp
	createFraudCheck(ctx, t, api, "smoke_paysim_"+stamp, programID)
	startApprovedLiveRun(ctx, t, api, programID)
	waitForChampion(ctx, t, api)
	held, p95 := checkMany(ctx, t, api, programID)
	if p95 > maxCheckP95 {
		t.Fatalf("check p95 = %v, want at most %v", p95, maxCheckP95)
	}
	if held.ActionId == nil {
		t.Fatal("no known fraud payment was held")
	}
	confirmHold(ctx, t, api, "online-"+time.Now().UTC().Format("2006-01-02"), *held.ActionId)
}
