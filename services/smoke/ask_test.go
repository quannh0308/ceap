//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	executedAskQuery = `SELECT action_id FROM "s3tablescatalog/ceap-%s-tables"."ceap"."actions" WHERE run_id = ? AND kind = 'ask' AND status = 'executed' LIMIT 1`
	answerQuery      = `SELECT count(*) FROM "s3tablescatalog/ceap-%s-tables"."ceap"."results" WHERE action_id = ? AND source = 'person'`
)

var (
	ordersFixture   = filepath.Join("..", "..", "fixtures", "olist_orders.csv")
	contactsFixture = filepath.Join("..", "..", "fixtures", "olist_contacts.csv")
	reviewTemplates = filepath.Join("..", "..", "apps", "review-request", "template", "templates")
)

func confirmOrdersDataset(ctx context.Context, t *testing.T, api *client.API, id string) {
	t.Helper()
	if d := uploadFixture(ctx, t, api, id, ordersFixture); d.Status != gen.READY {
		t.Fatalf("dataset = %+v, want READY", d)
	}
	d := waitForSchema(ctx, t, api, id)
	if d.Schema.TimeColumn == nil {
		t.Fatalf("schema = %+v, want a time column", d.Schema)
	}
	_, err := api.ConfirmSchema(ctx, id, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{"order_id"}, TimeColumn: *d.Schema.TimeColumn,
		PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func createReviewRequest(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) {
	t.Helper()
	installTemplateApp(ctx, t, "review-request")
	template := "review-request"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 {
		t.Fatalf("draft = %+v, err %v", draft, err)
	}
	spec := strings.Replace(draft.SpecYaml, "program: review-request", "program: "+programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
}

func readTemplate(t *testing.T, name string) *string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(reviewTemplates, name))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	return &text
}

func connectEmail(ctx context.Context, t *testing.T, api *client.API, programID, contactsID string) {
	t.Helper()
	cfg := storeEmail(ctx, t, api, programID, contactsID, requireEnv(t, "CEAP_SMOKE_SENDER"))
	if !cfg.Ask.Channels["email"].Enabled {
		t.Fatalf("email channel = %+v, want enabled", cfg.Ask.Channels["email"])
	}
}

func storeEmail(ctx context.Context, t *testing.T, api *client.API, programID, contactsID, from string) gen.ExecutorConfig {
	t.Helper()
	email := gen.AskChannelRequest{
		From:     &from,
		Contacts: &gen.ContactSource{Dataset: contactsID, Key: "order_id", Address: "email"},
		Subject:  readTemplate(t, "email-subject.txt"), Body: readTemplate(t, "email-body.txt"),
	}
	cfg, err := api.ConnectAsk(ctx, programID, gen.ExecutorConfigRequest{Ask: &gen.AskConfigRequest{Channels: gen.AskChannelsRequest{Email: &email}}})
	if err != nil || cfg.Ask == nil {
		t.Fatalf("config = %+v, err %v", cfg, err)
	}
	return cfg
}

func queryFirst(ctx context.Context, t *testing.T, sql, param string) string {
	t.Helper()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	reader := chooser.NewAthenaGapReader(athena.NewFromConfig(cfg), "ceap-"+stage, "unused", dataset.SleepContext)
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(15 * time.Second) {
		rows, err := reader.QueryRows(ctx, fmt.Sprintf(sql, stage), []string{"'" + param + "'"})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > 0 && rows[0][0] != "" && rows[0][0] != "0" {
			return rows[0][0]
		}
	}
	t.Fatalf("no row for %s", param)
	return ""
}

func answerOneAsk(ctx context.Context, t *testing.T, api *client.API, runID string) string {
	t.Helper()
	actionID := queryFirst(ctx, t, executedAskQuery, runID)
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(cfg)}
	key, err := secrets.GetSecret(ctx, fmt.Sprintf("ceap/%s/answer-token-key", requireEnv(t, "CEAP_SMOKE_STAGE")))
	if err != nil {
		t.Fatal(err)
	}
	answer := "5"
	token := result.SignToken(key, runID, actionID, time.Now().Add(result.TokenTTL))
	if _, err := api.PostResult(ctx, gen.ResultSubmission{Token: token, Kind: gen.Answer, Answer: &answer}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PostResult(ctx, gen.ResultSubmission{Token: token, Kind: gen.Answer, Answer: &answer}); err == nil {
		t.Fatal("a second answer was accepted")
	}
	return actionID
}

func TestLiveRunOfReviewRequestAsksAndCapturesAnAnswer(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	ordersID, contactsID, programID := "smoke_orders_"+stamp, "smoke_contacts_"+stamp, "smoke-review-"+stamp
	confirmOrdersDataset(ctx, t, api, ordersID)
	if d := uploadFixture(ctx, t, api, contactsID, contactsFixture); d.Status != gen.READY {
		t.Fatalf("contacts = %+v, want READY", d)
	}
	createReviewRequest(ctx, t, api, ordersID, programID)
	connectEmail(ctx, t, api, programID, contactsID)
	run := startApprovedLiveRun(ctx, t, api, programID)
	if run.Status != "succeeded" || run.Counts == nil || run.Preview == nil {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	asks := run.Preview.Proposed["ask"]
	if c := run.Counts; asks == 0 || c.Executed != asks || c.Deferred != 0 || c.Failed != 0 {
		t.Fatalf("counts = %+v, want %d executed with a cap of one ask per person", c, asks)
	}
	actionID := answerOneAsk(ctx, t, api, run.RunId)
	if n := queryFirst(ctx, t, answerQuery, actionID); n != "1" {
		t.Fatalf("results rows for %s = %s, want 1", actionID, n)
	}
	after, err := api.FetchRun(ctx, run.RunId)
	if err != nil || after.Counts == nil || after.Counts.Answered != 1 {
		t.Fatalf("run = %+v, err %v", after, err)
	}
}
