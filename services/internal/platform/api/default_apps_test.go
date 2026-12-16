package api

import (
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func buildDefaultAppDeps(t *testing.T) (Deps, *fakeAppRegistry) {
	t.Helper()
	deps, reg := buildAppDeps(t, "sub-mia")
	files := mustReadAppFiles(t)
	files["data-insights/app.yaml"] = &fstest.MapFile{Data: []byte("app: data-insights\nversion: 1.0.0\npublisher: ceap\nsummary: Checks.\ncontract: 1\ndefault: true\n" +
		"provides:\n  checks:\n    - kind: not_empty\n")}
	deps.Apps = mustLoadCatalog(t, files)
	return deps, reg
}

func findApp(t *testing.T, out map[string]any, id string) map[string]any {
	t.Helper()
	for _, raw := range out["items"].([]any) {
		item := raw.(map[string]any)
		if item["id"] == id {
			return item
		}
	}
	t.Fatalf("no app %s in %v", id, out)
	return nil
}

func TestADefaultAppIsInstalledWithoutAnInstallItem(t *testing.T) {
	deps, _ := buildDefaultAppDeps(t)
	code, out := callApps(t, deps, http.MethodGet, "/apps")
	item := findApp(t, out, "data-insights")
	installed, _ := item["installed"].(map[string]any)
	if code != http.StatusOK || item["installedByDefault"] != true || item["disabled"] != false || installed["installedBy"] != DefaultInstaller {
		t.Fatalf("%d %v", code, item)
	}
	if other := findApp(t, out, "catalog-fill"); other["installedByDefault"] != nil || other["installed"] != nil {
		t.Fatalf("catalog-fill %v", other)
	}
	code, detail := callApps(t, deps, http.MethodGet, "/apps/data-insights")
	if code != http.StatusOK || detail["installedByDefault"] != true || detail["installed"] == nil {
		t.Fatalf("%d %v", code, detail)
	}
}

func TestUninstallingADefaultAppDisablesItAndInstallBringsItBack(t *testing.T) {
	deps, reg := buildDefaultAppDeps(t)
	if code, out := callApps(t, deps, http.MethodPost, "/apps/data-insights/install"); code != http.StatusConflict {
		t.Fatalf("install of an installed default: %d %v", code, out)
	}
	if code, out := callApps(t, deps, http.MethodDelete, "/apps/data-insights/install"); code != http.StatusNoContent {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	if !reg.installs["data-insights"].Disabled {
		t.Fatalf("installs %v", reg.installs)
	}
	_, out := callApps(t, deps, http.MethodGet, "/apps")
	if item := findApp(t, out, "data-insights"); item["disabled"] != true || item["installed"] != nil {
		t.Fatalf("after uninstall %v", item)
	}
	if code, out := callApps(t, deps, http.MethodDelete, "/apps/data-insights/install"); code != http.StatusNotFound {
		t.Fatalf("second uninstall: %d %v", code, out)
	}
	if code, out := callApps(t, deps, http.MethodPost, "/apps/data-insights/install"); code != http.StatusOK {
		t.Fatalf("reinstall: %d %v", code, out)
	}
	if reg.installs["data-insights"].Disabled {
		t.Fatalf("still disabled %v", reg.installs)
	}
}

func mustLoadCatalog(t *testing.T, files fstest.MapFS) app.Catalog {
	t.Helper()
	catalog, err := app.LoadCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
