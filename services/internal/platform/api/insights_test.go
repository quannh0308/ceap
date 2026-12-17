package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type fakeFindings struct {
	list []check.Finding
	err  error
}

func (f fakeFindings) ListFindings(context.Context, string, int) ([]check.Finding, error) {
	return f.list, f.err
}

type fakeChecks struct {
	started []string
	err     error
}

func (f *fakeChecks) StartChecks(_ context.Context, id string, _ int) error {
	f.started = append(f.started, id)
	return f.err
}

func retailFindings() []check.Finding {
	prev := int64(4000)
	return []check.Finding{
		{CheckID: "not_empty:invoice", Kind: "not_empty", Column: "invoice", Rows: 10},
		{CheckID: "non_negative:price", Kind: "non_negative", Column: "price", Failing: 5, Rows: 10, Share: 0.5, Examples: []map[string]string{{"price": "-1"}}},
		{CheckID: "not_empty:description", Kind: "not_empty", Column: "description", Source: check.SourceBuiltIn, Failing: 4382, Rows: 10, Previous: &prev},
	}
}

func TestGetDatasetInsightsListsTheFailingChecksFirst(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.Findings = fakeFindings{list: retailFindings()}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	findings := body["findings"].([]any)
	first := findings[0].(map[string]any)
	if len(findings) != 2 || body["checksRun"] != 3.0 || first["checkId"] != "not_empty:description" || first["previous"] != 4000.0 {
		t.Fatalf("body %v", body)
	}
	if first["explain"] != "4,382 rows have no description. That is up from 4,000 in the previous version." || first["source"] != "built_in" {
		t.Fatalf("first %v", first)
	}
	roles := body["roles"].(map[string]any)
	if roles["timeColumn"] != "invoice_date" || body["summary"] != "0 rows and 0 columns, about each stock code, dated by invoice date." {
		t.Fatalf("roles %v summary %v", roles, body["summary"])
	}
}

func TestGetDatasetInsightsBeforeTheChecksRan(t *testing.T) {
	d := proposedRetail()
	d.Schema.Summary = "Sales lines of an online shop."
	code, body := serve(t, schemaDeps(d, "sub-1"), http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK || body["checksRun"] != 0.0 || len(body["findings"].([]any)) != 0 || body["summary"] != "Sales lines of an online shop." {
		t.Fatalf("%d %v", code, body)
	}
	deps := schemaDeps(d, "sub-1")
	deps.Findings = fakeFindings{err: errors.New("boom")}
	if code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", ""); code != http.StatusInternalServerError {
		t.Fatalf("%d %v", code, body)
	}
}

func TestGetDatasetInsightsSaysWhyTheChecksDidNotRun(t *testing.T) {
	d := proposedRetail()
	d.ChecksSkipped = "the checks did not run: Glue.ConcurrentRunsExceededException"
	d.Skipped = []dataset.Skip{{Step: "checks", Reason: "the checks did not run: timed out after 30 minutes"}}
	code, body := serve(t, schemaDeps(d, "sub-1"), http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK || body["checksSkipped"] != d.ChecksSkipped {
		t.Fatalf("%d %v", code, body)
	}
	steps, _ := body["skipped"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["reason"] != "the checks did not run: timed out after 30 minutes" {
		t.Fatalf("skipped %v", body["skipped"])
	}
	d.ChecksSkipped, d.Skipped = "", nil
	if _, body := serve(t, schemaDeps(d, "sub-1"), http.MethodGet, "/datasets/online_retail/insights", ""); body["checksSkipped"] != nil {
		t.Fatalf("body %v", body)
	}
}

func TestConfirmStillAnswersWhenTheChecksDoNotStart(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "user-sub-1")
	deps.Checks = &fakeChecks{err: errors.New("queue the checks: throttled")}
	if code, body := serve(t, deps, http.MethodPatch, "/datasets/online_retail/schema", confirmBody); code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
}

func TestGetDatasetCarriesTheFindings(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.Findings = fakeFindings{list: retailFindings()}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail", "")
	if code != http.StatusOK || len(body["findings"].([]any)) != 2 {
		t.Fatalf("%d %v", code, body)
	}
	deps.Findings = fakeFindings{err: errors.New("boom")}
	if code, _ := serve(t, deps, http.MethodGet, "/datasets/online_retail", ""); code != http.StatusInternalServerError {
		t.Fatalf("code %d", code)
	}
}

func TestRunDatasetChecksStartsTheJob(t *testing.T) {
	runner := &fakeChecks{}
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.Checks = runner
	code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/insights/run", "")
	if code != http.StatusAccepted || body["version"] != 2.0 || len(runner.started) != 1 {
		t.Fatalf("%d %v %v", code, body, runner.started)
	}
	runner.err = errors.New("glue down")
	if code, _ := serve(t, deps, http.MethodPost, "/datasets/online_retail/insights/run", ""); code != http.StatusInternalServerError {
		t.Fatalf("code %d", code)
	}
}

func TestRunDatasetChecksRefusals(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	if code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/insights/run", ""); code != http.StatusConflict || body["code"] != "checks_not_configured" {
		t.Fatalf("%d %v", code, body)
	}
	busy := proposedRetail()
	busy.Status = dataset.StatusProfiling
	deps = schemaDeps(busy, "sub-1")
	deps.Checks = &fakeChecks{}
	if code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/insights/run", ""); code != http.StatusConflict {
		t.Fatalf("%d %v", code, body)
	}
}

func TestConfirmingTheSchemaStartsTheChecks(t *testing.T) {
	runner := &fakeChecks{}
	deps := schemaDeps(proposedRetail(), "user-sub-1")
	deps.Checks = runner
	if code, body := serve(t, deps, http.MethodPatch, "/datasets/online_retail/schema", confirmBody); code != http.StatusOK || len(runner.started) != 1 {
		t.Fatalf("%d %v %v", code, body, runner.started)
	}
}

func TestGetDatasetInsightsTellsTheStoryWithCountsFromTheFindings(t *testing.T) {
	deps, reg := buildAppDeps(t, "sub-mia")
	reg.installs["catalog-fill"] = store.Install{AppID: "catalog-fill", Version: "1.0.0"}
	d := proposedRetail()
	d.Schema.RowNoun = "product line"
	d.Schema.About = []string{"Each row is one product line on an invoice of an online gift shop."}
	d.Schema.GoodFor = []string{"Filling product descriptions"}
	plain := schemaDeps(d, "sub-1")
	deps.Datasets, deps.Profiles, deps.Actor = plain.Datasets, plain.Profiles, plain.Actor
	deps.Findings = fakeFindings{list: append(retailFindings(), check.Finding{CheckID: "not_empty:customer_id", Kind: "not_empty", Column: "customer_id", Failing: 243007, Share: 0.227669})}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	story := body["story"].(map[string]any)
	needs := story["needs"].([]any)
	if story["source"] != "llm" || story["about"].([]any)[0] != d.Schema.About[0] || needs[0] != "4,382 product lines have no description." {
		t.Fatalf("story %v", story)
	}
	goodFor := story["goodFor"].([]any)
	if len(goodFor) != 2 || !strings.HasPrefix(goodFor[0].(string), "Fill the 4,382 missing descriptions") || !strings.HasSuffix(goodFor[1].(string), "(data-fix).") {
		t.Fatalf("goodFor %v", goodFor)
	}
	first := body["findings"].([]any)[1].(map[string]any)
	fit := first["fit"].(map[string]any)
	if first["sentence"] != "4,382 product lines have no description." || fit["kind"] != "auto_fill" || fit["template"] != "catalog-fill" {
		t.Fatalf("finding %v", first)
	}
}

func TestGetDatasetInsightsBuildsAStoryWithoutTheLanguageModel(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.Findings = fakeFindings{list: retailFindings()}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	story := body["story"].(map[string]any)
	if code != http.StatusOK || story["source"] != "rules" || len(story["about"].([]any)) != 2 || story["needs"].([]any)[0] != "4,382 rows have no description." {
		t.Fatalf("%d %v", code, story)
	}
	deps.Profiles = fakeProfiles{err: errors.New("boom")}
	if code, _ := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", ""); code < 500 {
		t.Fatalf("code %d", code)
	}
}

func TestGetDatasetInsightsShowsValueTiersAndTheirNeeds(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	tiers := check.Finding{CheckID: "value_tier:amount", Kind: check.KindValueTier, Column: "amount", Rows: 100,
		Tiers: map[string]int64{"top": 5, "at_risk": 0, "dormant": 1200, "new": 10, "growing": 80}}
	deps.Findings = fakeFindings{list: append(retailFindings(), tiers)}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	value := body["valueTiers"].(map[string]any)
	list := value["tiers"].([]any)
	top := list[0].(map[string]any)
	if body["checksRun"] != 3.0 || value["customers"] != 100.0 || len(list) != 5 || top["customers"] != 5.0 || top["template"] != "customer-value-reward" {
		t.Fatalf("value %v", value)
	}
	needs := body["story"].(map[string]any)["needs"].([]any)
	if needs[0] != "5 top customers by amount: install the customer-value app to reward them." ||
		needs[1] != "1,200 dormant customers by amount: install the customer-value app to wake them up." {
		t.Fatalf("needs %v", needs)
	}
}

func TestAColumnThatListsProblemsIsNotAnEmptyFinding(t *testing.T) {
	deps := schemaDeps(proposedRetail(), "sub-1")
	deps.Findings = fakeFindings{list: append(retailFindings(), check.Finding{CheckID: "not_empty:errors", Kind: "not_empty", Column: "errors", Failing: 9, Rows: 10, Share: 0.9})}
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/insights", "")
	if code != http.StatusOK || len(body["findings"].([]any)) != 2 {
		t.Fatalf("%d %v", code, body["findings"])
	}
}
