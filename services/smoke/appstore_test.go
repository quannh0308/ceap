//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func installTemplateApp(ctx context.Context, t *testing.T, id string) {
	t.Helper()
	installSmokeApp(ctx, t, newTokenClient(ctx, t), id)
}

func requireStatus(t *testing.T, what string, err error, got, want int, body []byte) {
	t.Helper()
	if err != nil || got != want {
		t.Fatalf("%s: %v status %d, want %d: %s", what, err, got, want, body)
	}
}

func removeIfInstalled(t *testing.T, c *gen.ClientWithResponses, id string) {
	got, err := c.GetAppWithResponse(context.Background(), id)
	if err != nil || got.JSON200 == nil || got.JSON200.Installed == nil {
		return
	}
	if out, err := c.UninstallAppWithResponse(context.Background(), id); err != nil || out.StatusCode() != http.StatusNoContent {
		t.Errorf("clean up %s: %v", id, err)
	}
}

func TestAppStoreInstallEnableAndUninstall(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	c, api := newTokenClient(ctx, t), signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	datasetID, programID := "smoke_appstore_"+stamp, "smoke-appstore-"+stamp
	confirmRetailDataset(ctx, t, api, datasetID)
	if got, err := c.GetAppWithResponse(ctx, "catalog-fill"); err != nil || got.JSON200 == nil || got.JSON200.Installed != nil {
		t.Fatalf("catalog-fill must start uninstalled: %v %s", err, got.Body)
	}
	install, err := c.InstallAppWithResponse(ctx, "catalog-fill")
	requireStatus(t, "install", err, install.StatusCode(), http.StatusOK, install.Body)
	t.Cleanup(func() { removeIfInstalled(t, c, "catalog-fill") })
	template := "catalog-fill"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := api.CreateProgram(ctx, replaceProgramID(draft.SpecYaml, programID), draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	enable, err := c.EnableProgramAppWithResponse(ctx, programID, "catalog-fill")
	requireStatus(t, "enable", err, enable.StatusCode(), http.StatusNoContent, enable.Body)
	listed, err := c.ListProgramAppsWithResponse(ctx, programID)
	if err != nil || listed.JSON200 == nil || len(listed.JSON200.Items) != 1 || listed.JSON200.Items[0].AppId != "catalog-fill" {
		t.Fatalf("enabled apps: %v %s", err, listed.Body)
	}
	uninstall, err := c.UninstallAppWithResponse(ctx, "catalog-fill")
	requireStatus(t, "uninstall", err, uninstall.StatusCode(), http.StatusNoContent, uninstall.Body)
	after, err := c.ListProgramAppsWithResponse(ctx, programID)
	if err != nil || after.JSON200 == nil || len(after.JSON200.Items) != 0 {
		t.Fatalf("uninstall left enables: %v %s", err, after.Body)
	}
	refused, err := c.PostProgramDraftWithResponse(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	requireStatus(t, "draft after uninstall", err, refused.StatusCode(), http.StatusBadRequest, refused.Body)
}
