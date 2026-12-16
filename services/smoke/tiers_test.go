//go:build smoke

package smoke

import (
	"context"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestCustomerValueTemplatesFindTopAndDormantCustomersOnPaySim(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	datasetID := requireEnv(t, "CEAP_SMOKE_PAYSIM_DATASET")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := signInAPI(ctx, t)
	installTemplateApp(ctx, t, "customer-value")
	stamp := time.Now().UTC().Format("200601021504")
	for _, template := range []string{"customer-value-reward", "customer-value-dormant"} {
		programID := strings.Replace(template, "customer-value", "smoke-tier", 1) + "-" + stamp
		t.Cleanup(func() {
			deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
		})
		draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
		if err != nil || len(draft.Problems) > 0 {
			t.Fatalf("%s: draft %+v err %v", template, draft, err)
		}
		spec := strings.Replace(draft.SpecYaml, "program: "+template, "program: "+programID, 1)
		spec = strings.Replace(spec, "schedule: weekly(MON) 06:00", "schedule: manual", 1)
		if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
			t.Fatal(err)
		}
		run := recordDryRun(ctx, t, api, programID, gen.PreviewRequest{})
		if run.Status != "succeeded" || run.Preview == nil || run.Preview.GapsFound == 0 {
			t.Fatalf("%s: run %+v error %+v", template, run, run.Error)
		}
		t.Logf("%s: %d of %d rows found, %d eligible, proposed %v", template, run.Preview.GapsFound, run.Preview.DatasetRows, run.Preview.EligibleGaps, run.Preview.Proposed)
	}
}
