package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type adminTest struct {
	deps    Deps
	reg     *fakeAppRegistry
	enables *fakeEnables
	audit   *fakeAudit
	dep     *fakeDeployer
	links   *fakeConnectorRegistry
	sched   *fakeConnectorSchedules
}

func newAdminTest(t testing.TB) *adminTest {
	deps, reg := buildAppDeps(t.(*testing.T), "sub-mia")
	a := &adminTest{deps: deps, reg: reg, enables: deps.AppEnables.(*fakeEnables), audit: deps.Audit.(*fakeAudit)}
	a.dep = &fakeDeployer{secrets: map[string]string{}}
	a.links, a.sched = &fakeConnectorRegistry{links: map[string]app.ConnectorLink{}}, &fakeConnectorSchedules{}
	a.deps.AppDeployer = a.dep
	a.deps.Connectors = ConnectorDeps{Registry: a.links, Schedules: a.sched}
	a.deps.Programs = &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1}}}
	a.deps.Now = func() time.Time { return fixedNow }
	return a
}

func (a *adminTest) call(t testing.TB, method, path, body string) (code int, out map[string]any, raw string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newTestHandler(config.Config{Stage: "dev"}, a.deps).ServeHTTP(rec, req)
	out = map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out, rec.Body.String()
}

func TestEnableAndDisableAnAppForAProgram(t *testing.T) {
	a := newAdminTest(t)
	a.reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill"}
	if code, out, _ := a.call(t, http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", ""); code != http.StatusNoContent {
		t.Fatalf("enable %d %v", code, out)
	}
	code, out, _ := a.call(t, http.MethodGet, "/programs/catalog-fill/apps", "")
	items, _ := out["items"].([]any)
	if code != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["enabledBy"] != "sub-mia" {
		t.Fatalf("list %d %v", code, out)
	}
	if code, _, _ := a.call(t, http.MethodDelete, "/programs/catalog-fill/apps/catalog-fill", ""); code != http.StatusNoContent {
		t.Fatalf("disable %d", code)
	}
	if code, out, _ := a.call(t, http.MethodDelete, "/programs/catalog-fill/apps/catalog-fill", ""); code != http.StatusNotFound || out["code"] != "not_found" {
		t.Fatalf("second disable %d %v", code, out)
	}
	want := "enable program:catalog-fill/app:catalog-fill, disable program:catalog-fill/app:catalog-fill"
	if got := a.audit.actions(); got != want {
		t.Fatalf("audit %q", got)
	}
}

func TestAppWriteRefusals(t *testing.T) {
	cases := []struct {
		name, method, path, body, code string
		status                         int
		setup                          func(a *adminTest)
	}{
		{"enable not installed", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", "app_not_installed", 400, nil},
		{"enable unknown app", http.MethodPut, "/programs/catalog-fill/apps/none", "", "not_found", 404, nil},
		{"enable unknown program", http.MethodPut, "/programs/other/apps/catalog-fill", "", "program_not_found", 404, func(a *adminTest) { a.deps.Programs = &memPrograms{} }},
		{"enable not approver", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", "not_an_approver", 403, denyApprover},
		{"disable not approver", http.MethodDelete, "/programs/catalog-fill/apps/catalog-fill", "", "not_an_approver", 403, denyApprover},
		{"install not approver", http.MethodPost, "/apps/catalog-fill/install", "", "not_an_approver", 403, denyApprover},
		{"uninstall not approver", http.MethodDelete, "/apps/catalog-fill/install", "", "not_an_approver", 403, denyApprover},
		{"config not approver", http.MethodPut, "/apps/slack-ask/config", `{}`, "not_an_approver", 403, denyApprover},
		{"enable no person", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", "unauthorized", 401, func(a *adminTest) {
			a.deps.Person = func(context.Context) string { return "" }
		}},
		{"config unknown key", http.MethodPut, "/apps/slack-ask/config", `{"values":{"nope":"x"}}`, "invalid_request", 400, installSlack},
		{"config secret in values", http.MethodPut, "/apps/slack-ask/config", `{"values":{"bot_token":"x"}}`, "invalid_request", 400, installSlack},
		{"config empty value", http.MethodPut, "/apps/slack-ask/config", `{"secrets":{"bot_token":" "}}`, "invalid_request", 400, installSlack},
		{"config not installed", http.MethodPut, "/apps/slack-ask/config", `{"secrets":{"bot_token":"x"}}`, "not_found", 404, nil},
		{"config no deployer", http.MethodPut, "/apps/slack-ask/config", `{"secrets":{"bot_token":"x"}}`, "runtime_not_supported", 400, func(a *adminTest) {
			installSlack(a)
			a.deps.AppDeployer = nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newAdminTest(t)
			if tc.setup != nil {
				tc.setup(a)
			}
			code, out, _ := a.call(t, tc.method, tc.path, tc.body)
			if code != tc.status || out["code"] != tc.code {
				t.Fatalf("code %d out %v", code, out)
			}
			if len(a.audit.entries) != 0 {
				t.Fatalf("a refused call wrote audit %v", a.audit.entries)
			}
		})
	}
}

func denyApprover(a *adminTest) { a.deps.IsAppApprover = func(context.Context) bool { return false } }

func installSlack(a *adminTest) {
	a.reg.installs["slack-ask"] = store.Install{AppID: "slack-ask", Runtime: app.RuntimeLambda, StackName: "ceap-dev-app-slack-ask"}
}

func TestPutAppConfigKeepsSecretsWriteOnly(t *testing.T) {
	a := newAdminTest(t)
	installSlack(a)
	code, out, _ := a.call(t, http.MethodPut, "/apps/slack-ask/config", `{"secrets":{"bot_token":"xoxb-planted"}}`)
	if code != http.StatusNoContent {
		t.Fatalf("code %d out %v", code, out)
	}
	if a.dep.secrets["ceap/dev/app/slack-ask/bot_token"] != "xoxb-planted" {
		t.Fatalf("secrets %v", a.dep.secrets)
	}
	_, detail, raw := a.call(t, http.MethodGet, "/apps/slack-ask", "")
	installed := detail["installed"].(map[string]any)
	if strings.Contains(raw, "xoxb-planted") || installed["secretsSet"].([]any)[0] != "bot_token" {
		t.Fatalf("detail %s", raw)
	}
	if got := a.audit.actions(); got != "configure app:slack-ask" {
		t.Fatalf("audit %q", got)
	}
}

func TestNoResponseShowsASecretConfigValue(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		a := newAdminTest(t)
		installSlack(a)
		secret := "s3cr" + rapid.StringMatching(`[A-Za-z0-9]{8,20}`).Draw(rt, "secret")
		body, _ := json.Marshal(map[string]any{"secrets": map[string]string{"bot_token": secret}})
		if code, _, raw := a.call(t, http.MethodPut, "/apps/slack-ask/config", string(body)); code != http.StatusNoContent || strings.Contains(raw, secret) {
			rt.Fatalf("put %d %s", code, raw)
		}
		for _, path := range []string{"/apps", "/apps/slack-ask"} {
			if _, _, raw := a.call(t, http.MethodGet, path, ""); strings.Contains(raw, secret) {
				rt.Fatalf("%s shows the secret: %s", path, raw)
			}
		}
	})
}

func TestUninstallDisablesEveryProgramAndRemovesConnectors(t *testing.T) {
	a := newAdminTest(t)
	installSlack(a)
	in := a.reg.installs["slack-ask"]
	in.SecretsSet = []string{"bot_token"}
	a.reg.installs["slack-ask"] = in
	for _, p := range []string{"catalog-fill", "review-request"} {
		a.enables.items[p+"|slack-ask"] = store.AppEnable{ProgramID: p, AppID: "slack-ask"}
	}
	a.enables.items["review-request|catalog-fill"] = store.AppEnable{ProgramID: "review-request", AppID: "catalog-fill"}
	a.links.links["trips/slack-ask"] = app.ConnectorLink{DatasetID: "trips", AppID: "slack-ask", ScheduleName: "sched-trips"}
	a.links.links["trips/other"] = app.ConnectorLink{DatasetID: "trips", AppID: "other", ScheduleName: "sched-other"}
	if code, out, _ := a.call(t, http.MethodDelete, "/apps/slack-ask/install", ""); code != http.StatusNoContent {
		t.Fatalf("code %d out %v", code, out)
	}
	if len(a.enables.items) != 1 || len(a.links.links) != 1 || len(a.sched.deleted) != 1 || a.sched.deleted[0] != "sched-trips" {
		t.Fatalf("enables %v links %v schedules %v", a.enables.items, a.links.links, a.sched.deleted)
	}
	if strings.Join(a.dep.dropped, ",") != "ceap/dev/app/slack-ask/bot_token,ceap/dev/app/slack-ask/signing-key" {
		t.Fatalf("dropped %v", a.dep.dropped)
	}
	want := "disable program:catalog-fill/app:slack-ask, disable program:review-request/app:slack-ask, uninstall app:slack-ask"
	if got := a.audit.actions(); got != want {
		t.Fatalf("audit %q", got)
	}
}

func TestUninstallLeavesNoEnableForThatApp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		a := newAdminTest(t)
		a.reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill"}
		programs := rapid.SliceOfDistinct(rapid.StringMatching(`[a-z]{3,8}`), func(s string) string { return s }).Draw(rt, "programs")
		for _, p := range programs {
			a.enables.items[p+"|catalog-fill"] = store.AppEnable{ProgramID: p, AppID: "catalog-fill"}
			a.enables.items[p+"|slack-ask"] = store.AppEnable{ProgramID: p, AppID: "slack-ask"}
		}
		if code, _, _ := a.call(t, http.MethodDelete, "/apps/catalog-fill/install", ""); code != http.StatusNoContent {
			rt.Fatalf("code %d", code)
		}
		left, _ := a.enables.ListAppPrograms(context.Background(), "catalog-fill")
		kept, _ := a.enables.ListAppPrograms(context.Background(), "slack-ask")
		if len(left) != 0 || len(kept) != len(programs) {
			rt.Fatalf("left %v kept %d of %d", left, len(kept), len(programs))
		}
	})
}

type adminFailure struct {
	name, method, path, body string
	setup                    func(a *adminTest)
}

func TestAppAdminReportsStoreErrors(t *testing.T) {
	cases := []adminFailure{
		{"enable put", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", func(a *adminTest) {
			a.reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill"}
			a.enables.err = errors.New("boom")
		}},
		{"enable audit", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", func(a *adminTest) {
			a.reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill"}
			a.audit.err = errors.New("boom")
		}},
		{"disable delete", http.MethodDelete, "/programs/catalog-fill/apps/catalog-fill", "", func(a *adminTest) { a.enables.err = errors.New("boom") }},
		{"list", http.MethodGet, "/programs/catalog-fill/apps", "", func(a *adminTest) { a.enables.err = errors.New("boom") }},
		{"uninstall enables", http.MethodDelete, "/apps/slack-ask/install", "", func(a *adminTest) {
			installSlack(a)
			a.enables.err = errors.New("boom")
		}},
		{"uninstall connectors", http.MethodDelete, "/apps/slack-ask/install", "", func(a *adminTest) {
			installSlack(a)
			a.links.listErr = errors.New("boom")
		}},
		{"uninstall schedules", http.MethodDelete, "/apps/slack-ask/install", "", func(a *adminTest) {
			installSlack(a)
			a.links.links["d/slack-ask"] = app.ConnectorLink{DatasetID: "d", AppID: "slack-ask"}
			a.sched.err = errors.New("boom")
		}},
		{"config registry", http.MethodPut, "/apps/slack-ask/config", `{"secrets":{"bot_token":"x"}}`, func(a *adminTest) {
			installSlack(a)
			a.reg.err = errors.New("boom")
		}},
		{"enable installs", http.MethodPut, "/programs/catalog-fill/apps/catalog-fill", "", func(a *adminTest) { a.reg.err = errors.New("boom") }},
	}
	runAdminFailures(t, cases)
}

func runAdminFailures(t *testing.T, cases []adminFailure) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newAdminTest(t)
			tc.setup(a)
			if code, out, _ := a.call(t, tc.method, tc.path, tc.body); code != http.StatusInternalServerError {
				t.Fatalf("code %d out %v", code, out)
			}
		})
	}
}

func TestDraftRefusesATemplateOfAnAppThatIsNotInstalled(t *testing.T) {
	st := &memPrograms{}
	deps := draftDeps(st, confirmedDatasets(), fakeDrafter{})
	catalogDeps, reg := buildAppDeps(t, "sub-mia")
	deps.Apps, deps.AppRegistry = catalogDeps.Apps, reg
	body := `{"datasetId":"online_retail","template":"catalog-fill"}`
	if code, out := serve(t, deps, http.MethodPost, "/programs/draft", body); code != http.StatusBadRequest || out["code"] != "app_not_installed" ||
		out["message"] != "template catalog-fill belongs to app catalog-fill, which is not installed; install it on the App Store page first" {
		t.Fatalf("code %d out %v", code, out)
	}
	reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill"}
	if code, out := serve(t, deps, http.MethodPost, "/programs/draft", body); code != http.StatusOK {
		t.Fatalf("installed: code %d out %v", code, out)
	}
	reg.err = errors.New("boom")
	if code, _ := serve(t, deps, http.MethodPost, "/programs/draft", body); code != http.StatusInternalServerError {
		t.Fatalf("registry error: code %d", code)
	}
}

func TestReadApproverGroup(t *testing.T) {
	cases := []struct {
		claim string
		want  bool
	}{
		{"[approvers]", true},
		{"[readers approvers]", true},
		{"readers,approvers", true},
		{"[readers]", false},
		{"", false},
		{"[approvers-old]", false},
	}
	for _, c := range cases {
		if got := readApproverGroup(map[string]string{"cognito:groups": c.claim}); got != c.want {
			t.Errorf("%q: got %v", c.claim, got)
		}
	}
}

type purgeInvoker struct{ calls []app.ChannelRequest }

func (p *purgeInvoker) InvokeApp(_ context.Context, target app.Target, call app.SignedCall) ([]byte, error) {
	var req app.ChannelRequest
	_ = json.Unmarshal(call.Body, &req)
	if target.Name == "ceap-dev-app-rag-enrich" && app.VerifySignature([]byte("k"), call.Body, call.Signature) {
		p.calls = append(p.calls, req)
	}
	return []byte(`{"contract":1,"status":"sent","result":{"deletedIndexes":1}}`), nil
}

type staticKey struct{}

func (staticKey) GetSecret(context.Context, string) ([]byte, error) { return []byte("k"), nil }

func TestUninstallingAVectorAppPurgesItsIndexesFirst(t *testing.T) {
	a := newAdminTest(t)
	files := mustReadAppFiles(t)
	files["slack-ask/app.yaml"] = &fstest.MapFile{Data: []byte(slackManifest)}
	raw, _ := apps.Catalog.ReadFile("rag-enrich/app.yaml")
	files["rag-enrich/app.yaml"] = &fstest.MapFile{Data: raw}
	catalog, err := app.LoadCatalog(files)
	if err != nil {
		t.Fatal(err)
	}
	a.deps.Apps = catalog
	a.reg.installs["rag-enrich"] = store.Install{AppID: "rag-enrich", Runtime: app.RuntimeLambda, StackName: "ceap-dev-app-rag-enrich"}
	inv := &purgeInvoker{}
	a.deps.Connectors.Run = app.ConnectorDeps{Invoker: inv, Keys: staticKey{}}
	if code, out, _ := a.call(t, http.MethodDelete, "/apps/rag-enrich/install", ""); code != http.StatusNoContent {
		t.Fatalf("code %d out %v", code, out)
	}
	if len(inv.calls) != 1 || inv.calls[0].Kind != "purge" {
		t.Fatalf("calls %+v", inv.calls)
	}
	installSlack(a)
	if code, _, _ := a.call(t, http.MethodDelete, "/apps/slack-ask/install", ""); code != http.StatusNoContent || len(inv.calls) != 1 {
		t.Fatalf("slack uninstall %d calls %d", code, len(inv.calls))
	}
}
