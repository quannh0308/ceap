package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/app"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/store"
)

type fakeAppRegistry struct {
	installs map[string]store.Install
	recorded []store.AppVersion
	err      error
}

func (f *fakeAppRegistry) RecordAppVersion(_ context.Context, v store.AppVersion) (int, error) {
	f.recorded = append(f.recorded, v)
	return len(f.recorded), f.err
}

func (f *fakeAppRegistry) PutInstall(_ context.Context, in store.Install) error {
	if _, ok := f.installs[in.AppID]; ok {
		return store.ErrAppInstalled
	}
	f.installs[in.AppID] = in
	return nil
}

func (f *fakeAppRegistry) DeleteInstall(_ context.Context, id string) error {
	if _, ok := f.installs[id]; !ok {
		return store.ErrAppNotInstalled
	}
	delete(f.installs, id)
	return nil
}

func (f *fakeAppRegistry) ListInstalls(context.Context) ([]store.Install, error) {
	out := []store.Install{}
	for id := range f.installs {
		out = append(out, f.installs[id])
	}
	return out, f.err
}

const slackManifest = "app: slack-ask\nversion: 1.2.0\npublisher: ceap\nsummary: Ask through Slack.\ncontract: 1\n" +
	"provides:\n  channels:\n    - kind: ask\n      name: slack\n      runtime: lambda\n" +
	"config:\n  - key: bot_token\n    secret: true\npermissions:\n  - secrets: own\n  - network: [slack.com]\n"

func buildAppDeps(t *testing.T, person string) (Deps, *fakeAppRegistry) {
	t.Helper()
	files := fstest.MapFS{"slack-ask/app.yaml": {Data: []byte(slackManifest)}}
	for name, f := range mustReadAppFiles(t) {
		files[name] = f
	}
	catalog, err := app.LoadCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	reg := &fakeAppRegistry{installs: map[string]store.Install{}}
	return Deps{Apps: catalog, AppRegistry: reg, Person: func(context.Context) string { return person }}, reg
}

func mustReadAppFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	for _, name := range []string{"catalog-fill/app.yaml", "catalog-fill/template/program.yaml", "catalog-fill/template/gaps.sql"} {
		raw, err := apps.Catalog.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = &fstest.MapFile{Data: raw}
	}
	return out
}

func callApps(t *testing.T, deps Deps, method, path string) (code int, out map[string]any) {
	t.Helper()
	deps.Now = func() time.Time { return fixedNow }
	rec := httptest.NewRecorder()
	NewHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
	out = map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

func TestListAppsShowsTheInstallState(t *testing.T) {
	deps, reg := buildAppDeps(t, "sub-mia")
	reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill", Registry: 1, Version: "1.0.0", InstalledBy: "sub-mia", InstalledAt: fixedNow}
	code, out := callApps(t, deps, http.MethodGet, "/apps")
	items, _ := out["items"].([]any)
	if code != http.StatusOK || len(items) != 2 {
		t.Fatalf("code %d out %v", code, out)
	}
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	if first["id"] != "catalog-fill" || first["runtime"] != "declarative" || first["installed"] == nil {
		t.Fatalf("first %v", first)
	}
	provides := second["provides"].(map[string]any)
	if second["runtime"] != "lambda" || second["installed"] != nil || !cmp.Equal(provides["channels"], []any{"ask/slack"}) {
		t.Fatalf("second %v", second)
	}
}

func TestGetAppReturnsConfigAndPermissions(t *testing.T) {
	deps, _ := buildAppDeps(t, "sub-mia")
	code, out := callApps(t, deps, http.MethodGet, "/apps/slack-ask")
	if code != http.StatusOK || out["manifestYaml"] != slackManifest {
		t.Fatalf("code %d out %v", code, out)
	}
	want := []any{map[string]any{"key": "bot_token", "secret": true}}
	if diff := cmp.Diff(want, out["config"]); diff != "" {
		t.Fatal(diff)
	}
	perms := out["permissions"].([]any)
	if len(perms) != 2 || perms[0].(map[string]any)["secrets"] != "own" {
		t.Fatalf("permissions %v", perms)
	}
	if code, out := callApps(t, deps, http.MethodGet, "/apps/none"); code != http.StatusNotFound || out["code"] != "not_found" {
		t.Fatalf("code %d out %v", code, out)
	}
}

func TestInstallAndUninstallADeclarativeApp(t *testing.T) {
	deps, reg := buildAppDeps(t, "sub-mia")
	code, out := callApps(t, deps, http.MethodPost, "/apps/catalog-fill/install")
	if code != http.StatusOK || out["installedBy"] != "sub-mia" || out["registryVersion"] != 1.0 || out["version"] != "1.0.0" {
		t.Fatalf("code %d out %v", code, out)
	}
	if len(reg.recorded) != 1 || reg.recorded[0].Hash == "" {
		t.Fatalf("recorded %v", reg.recorded)
	}
	if code, out := callApps(t, deps, http.MethodPost, "/apps/catalog-fill/install"); code != http.StatusConflict || out["code"] != "app_installed" {
		t.Fatalf("code %d out %v", code, out)
	}
	if code, _ := callApps(t, deps, http.MethodDelete, "/apps/catalog-fill/install"); code != http.StatusNoContent {
		t.Fatalf("code %d", code)
	}
	if code, out := callApps(t, deps, http.MethodDelete, "/apps/catalog-fill/install"); code != http.StatusNotFound || out["code"] != "not_found" {
		t.Fatalf("code %d out %v", code, out)
	}
}

type appRefusal struct {
	name, method, path, code string
	status                   int
	person                   string
}

func TestInstallRefusals(t *testing.T) {
	cases := []appRefusal{
		{"code app", http.MethodPost, "/apps/slack-ask/install", "runtime_not_supported", http.StatusBadRequest, "sub-mia"},
		{"unknown app", http.MethodPost, "/apps/none/install", "not_found", http.StatusNotFound, "sub-mia"},
		{"unknown uninstall", http.MethodDelete, "/apps/none/install", "not_found", http.StatusNotFound, "sub-mia"},
		{"no person install", http.MethodPost, "/apps/catalog-fill/install", "unauthorized", http.StatusUnauthorized, ""},
		{"no person uninstall", http.MethodDelete, "/apps/catalog-fill/install", "unauthorized", http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps, _ := buildAppDeps(t, tc.person)
			code, out := callApps(t, deps, tc.method, tc.path)
			if code != tc.status || out["code"] != tc.code {
				t.Fatalf("code %d out %v", code, out)
			}
		})
	}
}

func TestAppRoutesReportRegistryErrors(t *testing.T) {
	deps, reg := buildAppDeps(t, "sub-mia")
	reg.err = errors.New("boom")
	for _, tc := range [][2]string{{http.MethodGet, "/apps"}, {http.MethodGet, "/apps/catalog-fill"}, {http.MethodPost, "/apps/catalog-fill/install"}} {
		if code, _ := callApps(t, deps, tc[0], tc[1]); code != http.StatusInternalServerError {
			t.Fatalf("%v: code %d", tc, code)
		}
	}
}

func TestInstalledAppsChecksCatalogInstallAndChannel(t *testing.T) {
	deps, reg := buildAppDeps(t, "sub-mia")
	s := &Server{deps: deps}
	reg.installs["slack-ask"] = store.Install{AppID: "slack-ask"}
	installed := s.buildInstalledApps()
	cases := []struct{ id, kind, name, want string }{
		{"slack-ask", "ask", "slack", ""},
		{"slack-ask", "ask", "dm", "app slack-ask does not provide dm for ask"},
		{"slack-ask", "route", "slack", "app slack-ask does not provide slack for route"},
		{"catalog-fill", "ask", "slack", "app catalog-fill is not installed in this stage"},
		{"none-app", "ask", "slack", "app none-app is not in the catalog"},
	}
	for _, c := range cases {
		got, err := installed.CheckAppChannel(context.Background(), c.id, c.kind, c.name)
		if err != nil || got != c.want {
			t.Errorf("%v: got %q %v", c, got, err)
		}
	}
	reg.err = errors.New("boom")
	if _, err := installed.CheckAppChannel(context.Background(), "slack-ask", "ask", "slack"); err == nil {
		t.Fatal("registry error lost")
	}
	if (&Server{}).buildInstalledApps() != nil {
		t.Fatal("no registry must give no installed apps")
	}
}
