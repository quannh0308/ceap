package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const slackSpecYAML = `program: slack-fill
dataset: online_retail
gaps: gaps.sql
subject: stock_code
actions:
  - { kind: ask, who: catalog_owner, channel: "app:slack-ask/slack" }
arbitration: { priority: 40, budget: { asks_per_owner_per_day: 20 } }
holdout: 0.1
success: answered
`

func slackProgramDeps(t *testing.T, approver bool) (Deps, *memPrograms, *fakeEnables, *fakeAudit) {
	t.Helper()
	deps, reg := buildAppDeps(t, "sub-mia")
	reg.installs["slack-ask"] = store.Install{AppID: "slack-ask"}
	st := &memPrograms{}
	base := programDeps(st, confirmedDatasets())
	deps.Datasets, deps.Programs, deps.Profiles, deps.Actor = base.Datasets, base.Programs, base.Profiles, base.Actor
	deps.IsAppApprover = func(context.Context) bool { return approver }
	return deps, st, deps.AppEnables.(*fakeEnables), deps.Audit.(*fakeAudit)
}

func TestAnApproverCreatesANewProgramWithAnInstalledAppAndEnablesIt(t *testing.T) {
	deps, st, enables, audit := slackProgramDeps(t, true)
	code, body := serve(t, deps, http.MethodPost, "/programs", submission(slackSpecYAML, gapsSQL))
	if code != http.StatusCreated || len(st.versions) != 1 {
		t.Fatalf("status %d body %v", code, body)
	}
	e, ok := enables.items["slack-fill|slack-ask"]
	if !ok || e.EnabledBy != "sub-mia" || len(audit.entries) != 1 || audit.entries[0].Target != "program:slack-fill/app:slack-ask" {
		t.Fatalf("enables %v audit %v", enables.items, audit.entries)
	}
}

func TestANewProgramStillNeedsTheAppEnabledWhenTheCallerIsNotAnApprover(t *testing.T) {
	deps, st, enables, _ := slackProgramDeps(t, false)
	code, body := serve(t, deps, http.MethodPost, "/programs", submission(slackSpecYAML, gapsSQL))
	if code != http.StatusBadRequest || len(st.versions) != 0 || len(enables.items) != 0 || !strings.Contains(body["details"].([]any)[0].(map[string]any)["message"].(string), "not enabled") {
		t.Fatalf("status %d body %v", code, body)
	}
}

func TestAnExistingProgramIsNotEnabledByANewVersion(t *testing.T) {
	deps, st, enables, _ := slackProgramDeps(t, true)
	st.versions = []program.Version{{ID: "slack-fill", Version: 1, Hash: "old"}}
	if code, body := serve(t, deps, http.MethodPost, "/programs", submission(slackSpecYAML, gapsSQL)); code != http.StatusBadRequest || len(enables.items) != 0 {
		t.Fatalf("status %d body %v", code, body)
	}
}

func TestEnableOnCreateReportsStoreErrors(t *testing.T) {
	deps, _, enables, _ := slackProgramDeps(t, true)
	enables.err = errors.New("boom")
	if code, _ := serve(t, deps, http.MethodPost, "/programs", submission(slackSpecYAML, gapsSQL)); code != http.StatusInternalServerError {
		t.Fatalf("status %d", code)
	}
	deps, st, _, _ := slackProgramDeps(t, true)
	st.versions = nil
	deps.Programs = failingLatest{st}
	if code, _ := serve(t, deps, http.MethodPost, "/programs", submission(slackSpecYAML, gapsSQL)); code != http.StatusInternalServerError {
		t.Fatalf("status %d", code)
	}
}

type failingLatest struct{ *memPrograms }

func (failingLatest) GetLatestProgram(context.Context, string) (program.Version, error) {
	return program.Version{}, errors.New("boom")
}
