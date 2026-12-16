//go:build smoke

package smoke

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func confirmRetailDataset(ctx context.Context, t *testing.T, api *client.API, id string) {
	t.Helper()
	if d := uploadFixture(ctx, t, api, id, retailFixture); d.Status != gen.READY {
		t.Fatalf("dataset = %+v, want READY", d)
	}
	d := waitForSchema(ctx, t, api, id)
	if d.Schema.TimeColumn == nil {
		t.Fatalf("schema = %+v, want a time column", d.Schema)
	}
	_, err := api.ConfirmSchema(ctx, id, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{"stock_code"}, TimeColumn: *d.Schema.TimeColumn,
		PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func draftFromTemplate(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) gen.ProgramDraft {
	t.Helper()
	installTemplateApp(ctx, t, "catalog-fill")
	template := "catalog-fill"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Problems) > 0 || !strings.Contains(draft.SpecYaml, "subject: stock_code") {
		t.Fatalf("draft = %+v", draft)
	}
	draft.SpecYaml = replaceProgramID(draft.SpecYaml, programID)
	return draft
}

func replaceProgramID(specYAML, programID string) string {
	return strings.Replace(specYAML, "program: catalog-fill", "program: "+programID, 1)
}

func TestCreateCatalogFillAndDraftFromAGoal(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	datasetID, programID := "smoke_program_"+stamp, "smoke-catalog-"+stamp
	confirmRetailDataset(ctx, t, api, datasetID)
	draft := draftFromTemplate(ctx, t, api, datasetID, programID)
	created, isNew, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql)
	if err != nil || !isNew || created.Id != programID || created.Version != 1 {
		t.Fatalf("created = %+v, new %v, err %v", created, isNew, err)
	}
	fetched, err := api.FetchProgram(ctx, programID, nil)
	if err != nil || fetched.Hash != created.Hash || fetched.SpecYaml != draft.SpecYaml || fetched.GapsSql != draft.GapsSql {
		t.Fatalf("fetched = %+v, err %v, want hash %s", fetched, err, created.Hash)
	}
	again, isNew, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql)
	if err != nil || isNew || again.Version != 1 {
		t.Fatalf("again = %+v, new %v, err %v", again, isNew, err)
	}
	goal := "every product should have a description"
	fromGoal, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Goal: &goal})
	if err != nil || !strings.Contains(fromGoal.SpecYaml, "dataset: "+datasetID) || fromGoal.GapsSql == "" {
		t.Fatalf("goal draft = %+v, err %v", fromGoal, err)
	}
}
