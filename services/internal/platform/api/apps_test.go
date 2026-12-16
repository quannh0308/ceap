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
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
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
	if old, ok := f.installs[in.AppID]; ok && !old.Disabled {
		return store.ErrAppInstalled
	}
	f.installs[in.AppID] = in
	return nil
}

func (f *fakeAppRegistry) DisableInstall(_ context.Context, in store.Install) error {
	in.Disabled = true
	f.installs[in.AppID] = in
	return f.err
}

func (f *fakeAppRegistry) DeleteInstall(_ context.Context, id string) error {
	if _, ok := f.installs[id]; !ok {
		return store.ErrAppNotInstalled
	}
	delete(f.installs, id)
	return nil
}

func (f *fakeAppRegistry) SetInstallConfig(_ context.Context, id string, values map[string]string, set []string) error {
	in, ok := f.installs[id]
	if !ok {
		return store.ErrAppNotInstalled
	}
	in.Config, in.SecretsSet = values, set
	f.installs[id] = in
	return f.err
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
	return Deps{
		Apps: catalog, AppRegistry: reg, Person: func(context.Context) string { return person },
		AppEnables: newFakeEnables(), Audit: &fakeAudit{}, IsAppApprover: func(context.Context) bool { return true }, NewID: func() string { return "a1" },
	}, reg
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
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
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
	enables := deps.AppEnables.(*fakeEnables)
	enables.items["p1|slack-ask"] = store.AppEnable{ProgramID: "p1", AppID: "slack-ask"}
	installed, _ := s.buildInstalledApps(context.Background())
	cases := []struct{ id, kind, name, want string }{
		{"slack-ask", "ask", "slack", ""},
		{"slack-ask", "ask", "dm", "app slack-ask does not provide dm for ask"},
		{"slack-ask", "route", "slack", "app slack-ask does not provide slack for route"},
		{"catalog-fill", "ask", "slack", "app catalog-fill is not installed in this stage"},
		{"slack-ask", "ask", "slack", "app slack-ask is not enabled for program p2; enable it on the program page"},
		{"none-app", "ask", "slack", "app none-app is not in the catalog"},
	}
	for i, c := range cases {
		programID := "p1"
		if i == 4 {
			programID = "p2"
		}
		got, err := installed.CheckAppChannel(context.Background(), programID, c.id, c.kind, c.name)
		if err != nil || got != c.want {
			t.Errorf("%v: got %q %v", c, got, err)
		}
	}
	reg.err = errors.New("boom")
	if _, err := installed.CheckAppChannel(context.Background(), "p1", "slack-ask", "ask", "slack"); err == nil {
		t.Fatal("registry error lost")
	}
	enables.err = errors.New("boom")
	reg.err = nil
	if _, err := installed.CheckAppChannel(context.Background(), "p1", "slack-ask", "ask", "slack"); err == nil {
		t.Fatal("enable store error lost")
	}
	if got, _ := (&Server{}).buildInstalledApps(context.Background()); got != nil {
		t.Fatal("no registry must give no installed apps")
	}
}

type fakeDeployer struct {
	stacks   []app.StackRequest
	deleted  []string
	secrets  map[string]string
	dropped  []string
	stackErr error
}

func (f *fakeDeployer) CreateAppStack(_ context.Context, req app.StackRequest) error {
	f.stacks = append(f.stacks, req)
	return f.stackErr
}

func (f *fakeDeployer) DeleteAppStack(_ context.Context, name string) error {
	f.deleted = append(f.deleted, name)
	return nil
}

func (f *fakeDeployer) WriteAppSecret(_ context.Context, name string, value []byte) error {
	f.secrets[name] = string(value)
	return nil
}

func (f *fakeDeployer) DeleteAppSecret(_ context.Context, name string) error {
	f.dropped = append(f.dropped, name)
	return nil
}

const hookManifest = "app: hook-ask\nversion: 1.0.0\npublisher: ceap\nsummary: Ask through a hook.\ncontract: 1\n" +
	"provides:\n  channels:\n    - kind: ask\n      name: hook\n      runtime: external\n      endpoint: https://hooks.example.com/ceap\n"

func buildCodeAppDeps(t *testing.T) (Deps, *fakeAppRegistry, *fakeDeployer) {
	t.Helper()
	deps, reg := buildAppDeps(t, "sub-mia")
	files := fstest.MapFS{"slack-ask/app.yaml": {Data: []byte(slackManifest)}, "hook-ask/app.yaml": {Data: []byte(hookManifest)}}
	catalog, err := app.LoadCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	dep := &fakeDeployer{secrets: map[string]string{}}
	deps.Apps, deps.AppDeployer, deps.NewSigningKey = catalog, dep, func() string { return "key-1" }
	return deps, reg, dep
}

func callCodeApps(t *testing.T, deps Deps, method, path string) (code int, out map[string]any) {
	t.Helper()
	deps.Now = func() time.Time { return fixedNow }
	cfg := config.Config{Stage: "dev", ArtifactsBucket: "art", Region: "us-east-1", AppDeployerRole: "arn:role/deployer", AppCodePrefix: "apps/abc/"}
	rec := httptest.NewRecorder()
	newTestHandler(cfg, deps).ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
	out = map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

func TestInstallALambdaAppCreatesItsStackAndSigningKey(t *testing.T) {
	deps, reg, dep := buildCodeAppDeps(t)
	code, out := callCodeApps(t, deps, http.MethodPost, "/apps/slack-ask/install")
	if code != http.StatusOK || out["stackName"] != "ceap-dev-app-slack-ask" || out["stackStatus"] != "CREATE_IN_PROGRESS" || out["signingKey"] != nil {
		t.Fatalf("code %d out %v", code, out)
	}
	want := app.StackRequest{
		Name: "ceap-dev-app-slack-ask", TemplateURL: "https://art.s3.us-east-1.amazonaws.com/apps/abc/slack-ask/template.json",
		RoleARN: "arn:role/deployer", Parameters: map[string]string{"CodeBucket": "art", "CodeKey": "apps/abc/slack-ask/handler.zip"},
	}
	if diff := cmp.Diff([]app.StackRequest{want}, dep.stacks); diff != "" {
		t.Fatal(diff)
	}
	if dep.secrets["ceap/dev/app/slack-ask/signing-key"] != "key-1" || reg.installs["slack-ask"].Runtime != app.RuntimeLambda {
		t.Fatalf("secrets %v install %+v", dep.secrets, reg.installs["slack-ask"])
	}
	if code, _ := callCodeApps(t, deps, http.MethodPost, "/apps/slack-ask/install"); code != http.StatusConflict {
		t.Fatalf("second install: %d", code)
	}
	if code, _ := callCodeApps(t, deps, http.MethodDelete, "/apps/slack-ask/install"); code != http.StatusNoContent {
		t.Fatalf("uninstall: %d", code)
	}
	if len(dep.deleted) != 1 || dep.deleted[0] != "ceap-dev-app-slack-ask" || len(dep.dropped) != 1 || len(reg.installs) != 0 {
		t.Fatalf("deleted %v dropped %v", dep.deleted, dep.dropped)
	}
}

func TestInstallFailsWithInstallFailedWhenTheStackCannotBeCreated(t *testing.T) {
	deps, reg, dep := buildCodeAppDeps(t)
	dep.stackErr = app.ErrInstallFailed
	code, out := callCodeApps(t, deps, http.MethodPost, "/apps/slack-ask/install")
	if code != http.StatusBadGateway || out["code"] != "install_failed" || len(reg.installs) != 0 {
		t.Fatalf("code %d out %v", code, out)
	}
}

func TestInstallAnExternalAppShowsTheSigningKeyOnce(t *testing.T) {
	deps, reg, dep := buildCodeAppDeps(t)
	code, out := callCodeApps(t, deps, http.MethodPost, "/apps/hook-ask/install")
	if code != http.StatusOK || out["signingKey"] != "key-1" || out["runtime"] != "external" || len(dep.stacks) != 0 {
		t.Fatalf("code %d out %v", code, out)
	}
	if reg.installs["hook-ask"].Target != "https://hooks.example.com/ceap" {
		t.Fatalf("install %+v", reg.installs["hook-ask"])
	}
	_, listed := callCodeApps(t, deps, http.MethodGet, "/apps/hook-ask")
	installed, _ := listed["installed"].(map[string]any)
	if installed == nil || installed["signingKey"] != nil {
		t.Fatalf("listed %v", listed)
	}
	if code, _ := callCodeApps(t, deps, http.MethodDelete, "/apps/hook-ask/install"); code != http.StatusNoContent || len(dep.deleted) != 0 || len(dep.dropped) != 1 {
		t.Fatalf("uninstall %d deleted %v dropped %v", code, dep.deleted, dep.dropped)
	}
}
