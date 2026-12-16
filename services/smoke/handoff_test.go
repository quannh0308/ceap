//go:build smoke

package smoke

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"

	"github.com/quannh0308/ceap/services/internal/act/executor/handoff"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	winBackWindowDays = 30
	sentReceiptsQuery = `SELECT count(*) FROM "s3tablescatalog/ceap-%s-tables"."ceap"."results" WHERE program = ? AND kind = 'hand_off' AND value = 'sent'`
)

func createWinBack(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) {
	t.Helper()
	if reuse := os.Getenv("CEAP_SMOKE_PAYSIM_DATASET"); reuse != "" {
		datasetID = reuse
	} else {
		confirmPaysim(ctx, t, api, datasetID)
	}
	installTemplateApp(ctx, t, "customer-value")
	draftWinBack(ctx, t, api, datasetID, programID)
}

func confirmPaysim(ctx context.Context, t *testing.T, api *client.API, datasetID string) {
	t.Helper()
	if d := uploadFixture(ctx, t, api, datasetID, paysimFixture); d.Status != gen.READY {
		t.Fatalf("dataset = %+v, want READY", d)
	}
	d := waitForSchema(ctx, t, api, datasetID)
	if _, err := api.ConfirmSchema(ctx, datasetID, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{"name_orig"}, TimeColumn: "step", PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	}); err != nil {
		t.Fatal(err)
	}
}

func draftWinBack(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) {
	t.Helper()
	template := "customer-value"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 {
		t.Fatalf("draft = %+v, err %v", draft, err)
	}
	spec := strings.Replace(draft.SpecYaml, "program: customer-value", "program: "+programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
}

func readHandOff(ctx context.Context, t *testing.T, objects *s3.Client, bucket, key string) []handoff.Row {
	t.Helper()
	out, err := objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		t.Fatalf("read hand-off %s: %v", key, err)
	}
	defer out.Body.Close()
	var rows []handoff.Row
	scan := bufio.NewScanner(out.Body)
	scan.Buffer(make([]byte, 1<<20), 1<<20)
	for scan.Scan() {
		var r handoff.Row
		if err := json.Unmarshal(scan.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

func receiptStatus(i int) string {
	switch {
	case i%10 == 9:
		return "skipped"
	case i%25 == 24:
		return "failed"
	case i%7 == 6:
		return ""
	}
	return "sent"
}

func dropReceiptsFile(ctx context.Context, t *testing.T, objects *s3.Client, bucket, key string, rows []handoff.Row) map[string]int {
	t.Helper()
	counts, body := map[string]int{}, &bytes.Buffer{}
	enc := json.NewEncoder(body)
	for i := range rows {
		status := receiptStatus(i)
		if status == "" {
			continue
		}
		if err := enc.Encode(map[string]string{"receiptToken": rows[i].ReceiptToken, "status": status}); err != nil {
			t.Fatal(err)
		}
		counts[status]++
	}
	if _, err := objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(body.Bytes())}); err != nil {
		t.Fatalf("drop receipts file %s: %v", key, err)
	}
	return counts
}

func deleteProgramItems(ctx context.Context, t *testing.T, db *dynamodb.Client, table, programID string) {
	t.Helper()
	out, err := db.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String(table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "PROGRAM#" + programID}},
		ProjectionExpression:      aws.String("pk, sk"),
	})
	if err != nil {
		t.Errorf("list program items: %v", err)
		return
	}
	for _, item := range out.Items {
		if _, err := db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(table), Key: item}); err != nil {
			t.Errorf("delete program item: %v", err)
		}
	}
}

func TestWinBackHandsOffOneFileAndTakesReceipts(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	programID := "smoke-winback-" + stamp
	t.Cleanup(func() {
		deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
		_, _ = scheduler.NewFromConfig(cfg).DeleteSchedule(context.Background(), &scheduler.DeleteScheduleInput{Name: aws.String("ceap-" + stage + "-program-" + programID)})
	})
	createWinBack(ctx, t, api, "smoke_paysim_"+stamp, programID)
	run := startApprovedLiveRun(ctx, t, api, programID)
	if run.Status != "succeeded" || run.Counts == nil || run.Counts.Executed == 0 {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	bucket := readStackOutput(ctx, t, cloudformation.NewFromConfig(cfg), "ceap-"+stage+"-foundation", "ArtifactsBucket")
	key, receiptsKey := handoff.FileKey(programID, run.RunId, handoff.FormatJSONL), handoff.ReceiptsKey(programID, run.RunId)
	objects := s3.NewFromConfig(cfg)
	t.Cleanup(func() {
		for _, k := range []string{key, receiptsKey} {
			_, _ = objects.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(k)})
		}
	})
	rows := readHandOff(ctx, t, objects, bucket, key)
	if len(rows) != run.Counts.Executed {
		t.Fatalf("hand-off has %d rows, run executed %d", len(rows), run.Counts.Executed)
	}
	counts := dropReceiptsFile(ctx, t, objects, bucket, receiptsKey, rows)
	t.Logf("run %s: counts %+v, handed off %d, receipts %v, unknown %d, file s3://%s/%s",
		run.RunId, *run.Counts, len(rows), counts,
		len(rows)-counts["sent"]-counts["skipped"]-counts["failed"], bucket, key)
	measureWinBack(ctx, t, api, cfg, stage, programID, run.RunDay)
	waitForDelivery(ctx, t, api, programID, len(rows), counts)
}

func measureWinBack(ctx context.Context, t *testing.T, api *client.API, cfg aws.Config, stage, programID, day string) {
	t.Helper()
	queryFirst(ctx, t, sentReceiptsQuery, programID)
	runDay, err := time.Parse(time.DateOnly, day)
	if err != nil {
		t.Fatal(err)
	}
	asOf := runDay.AddDate(0, 0, winBackWindowDays).Format(time.DateOnly)
	runOutcomeJob(ctx, t, glue.NewFromConfig(cfg), "ceap-"+stage+"-outcomes", programID, asOf)
	readout, raw, err := api.FetchReadout(ctx, programID, gen.GetProgramReadoutParams{})
	if err != nil {
		t.Fatalf("readout: %v", err)
	}
	t.Logf("readout status %s: %s", readout.Status, raw)
	if readout.Arms.Treated.Outcomes == 0 || readout.Arms.Holdout.Outcomes == 0 {
		t.Fatalf("readout arms = %+v, want both arms measured", readout.Arms)
	}
}

func waitForDelivery(ctx context.Context, t *testing.T, api *client.API, programID string, handedOff int, counts map[string]int) {
	t.Helper()
	missing := handedOff - counts["sent"] - counts["skipped"] - counts["failed"]
	var got gen.ReadoutDelivery
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(15 * time.Second) {
		readout, _, err := api.FetchReadout(ctx, programID, gen.GetProgramReadoutParams{})
		if err != nil || readout.Delivery == nil {
			t.Fatalf("readout delivery = %+v, err %v", readout.Delivery, err)
		}
		got = *readout.Delivery
		want := gen.ReadoutDelivery{HandedOff: handedOff, Sent: counts["sent"], Skipped: counts["skipped"], Failed: counts["failed"], Pending: missing, ReceiptDays: got.ReceiptDays}
		if got == want {
			t.Logf("delivery from the receipts file: %+v", got)
			return
		}
	}
	t.Fatalf("delivery = %+v, want handed off %d, receipts %v and %d pending (a missing receipt is never sent)", got, handedOff, counts, missing)
}
