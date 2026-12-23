package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type memPacks struct{ items map[string]store.PackChoice }

func (m *memPacks) GetPacks(_ context.Context, family string) (store.PackChoice, bool, error) {
	c, ok := m.items[family]
	return c, ok, nil
}

func (m *memPacks) PutPacks(_ context.Context, family string, c store.PackChoice) error {
	m.items[family] = c
	return nil
}

func newPaysimFixture() (Deps, *memPacks) {
	fraud := pcol("isFraud", "bigint", 2, 5000, 0)
	fraud.Mean = ptrTo(0.0114)
	amount := pcol("amount", "double", 4990, 5000, 0)
	amount.Mean = ptrTo(180000.0)
	cat := shopCatalog{
		sets: map[string]dataset.Dataset{"paysim": {ID: "paysim", Version: 1, Status: dataset.StatusReady, RowCount: 5000,
			Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: []string{"step", "nameOrig"}}}},
		profiles: map[string][]dataset.ColumnProfile{"paysim": {
			pcol("step", "bigint", 743, 5000, 0), pcol("type", "string", 5, 5000, 0), amount, pcol("nameOrig", "string", 5000, 5000, 0),
			pcol("oldbalanceOrg", "double", 3000, 5000, 0), pcol("newbalanceOrig", "double", 2000, 5000, 0), pcol("nameDest", "string", 4999, 5000, 0),
			pcol("oldbalanceDest", "double", 3000, 5000, 0), pcol("newbalanceDest", "double", 3000, 5000, 0), fraud, pcol("isFlaggedFraud", "bigint", 2, 5000, 0),
		}},
	}
	stored := business.Stored{Dataset: "paysim", Result: business.Result{Reads: []business.Read{{Dataset: "paysim", Version: 1}},
		Questions: []business.Fact{{Kind: "rate", Dataset: "paysim", Columns: []string{"type", "isFraud"}, Finding: "Fraud is 2.5x higher for cash withdrawal."}}}, MinedAt: fixedNow}
	choices := &memPacks{items: map[string]store.PackChoice{}}
	return Deps{DatasetVersions: cat, Profiles: cat, Datasets: cat, Programs: &keyedPrograms{byID: map[string]program.Version{}}, Readouts: ReadoutDeps{Queries: &homeQueries{}},
		Questions: &memQuestions{items: map[string]business.Stored{"paysim": stored}}, PackChoices: choices,
		Person: func(context.Context) string { return "mia" }, Now: func() time.Time { return fixedNow }}, choices
}

func TestPacksSuggestConfirmAndAnswer(t *testing.T) {
	deps, choices := newPaysimFixture()
	code, body := serve(t, deps, http.MethodGet, "/packs", "")
	if code != http.StatusOK || len(body["packs"].([]any)) != 4 {
		t.Fatalf("packs %d %v", code, body)
	}
	_, body = serve(t, deps, http.MethodGet, "/families/paysim/packs", "")
	sug := body["suggestion"].(map[string]any)
	if body["confirmed"] != false || sug["pack"] != "bank@1.1.0" || !strings.HasPrefix(sug["reason"].(string), "11 of 11 columns match the bank pack, and the fraud flag") ||
		fmt.Sprint(body["packs"]) != "[general@1.0.0 bank@1.1.0]" {
		t.Fatalf("before confirm %v", body)
	}
	if code, _ := serve(t, deps, http.MethodPut, "/families/paysim/packs", `{"packs":["nope@1.0.0"]}`); code != http.StatusBadRequest {
		t.Fatalf("unknown pack status %d", code)
	}
	code, body = serve(t, deps, http.MethodPut, "/families/paysim/packs", `{"packs":["bank@1.0.0"]}`)
	if code != http.StatusOK || body["confirmed"] != true || strings.Join(choices.items["paysim"].Packs, ",") != "general@1.0.0,bank@1.0.0" {
		t.Fatalf("confirm %d %v %v", code, body, choices.items)
	}
	_, body = serve(t, deps, http.MethodGet, "/datasets/paysim/home", "")
	answers := map[string]map[string]any{}
	for _, a := range body["answers"].([]any) {
		answers[a.(map[string]any)["name"].(string)] = a.(map[string]any)
	}
	if answers["fraud"]["state"] != "can_learn" || !strings.HasPrefix(answers["fraud"]["reason"].(string), "57 of 5,000 transactions are fraud (1.1%)") {
		t.Fatalf("fraud %v", answers["fraud"])
	}
	if answers["dormant-account"]["state"] != "refused" || body["pages"].(map[string]any)["products"] != false {
		t.Fatalf("dormant %v pages %v", answers["dormant-account"], body["pages"])
	}
	first := body["actions"].([]any)[0].(map[string]any)
	if first["id"] != "install-fraud-check" || first["link"] != "/apps/fraud-check" || !strings.Contains(first["why"].(string), "Small sample: 57 fraud rows") {
		t.Fatalf("actions %v", body["actions"])
	}
	if len(body["standsOut"].([]any)) != 1 {
		t.Fatalf("stands out %v", body["standsOut"])
	}
}

func TestBrainListsOnlyThePackOutcomesOnABankFamily(t *testing.T) {
	deps, choices := newPaysimFixture()
	choices.items["paysim"] = store.PackChoice{Packs: []string{"general@1.0.0", "bank@1.0.0"}}
	_, body := serve(t, deps, http.MethodGet, "/datasets/paysim/brain", "")
	states := map[string]string{}
	for _, m := range body["models"].([]any) {
		states[m.(map[string]any)["name"].(string)] = m.(map[string]any)["state"].(string)
	}
	if len(states) != 2 || states["fraud"] != "by_app" || states["dormant-account"] != "refused" || states["low-score-risk"] != "" || states["loan-default"] != "" {
		t.Fatalf("models %v", states)
	}
	fraud := body["models"].([]any)[0].(map[string]any)
	notice := body["loop"].([]any)[0].(map[string]any)
	if fraud["positives"] != 57.0 || fraud["examples"] != 5000.0 || notice["state"] != "done" || strings.Contains(fraud["reason"].(string), "order") {
		t.Fatalf("fraud %v, notice %v", fraud, notice)
	}
	reason := fraud["reason"].(string)
	if !strings.Contains(reason, "it is not installed, so nothing learns it now") || strings.Contains(reason, "learned by the") || strings.Contains(reason, "CEAP's own model learns") {
		t.Fatalf("the Learned card says the app learns it while it is not installed: %q", reason)
	}
}

func TestTheFraudProposalPointsAtTheFraudCheckApp(t *testing.T) {
	deps, choices := newPaysimFixture()
	choices.items["paysim"] = store.PackChoice{Packs: []string{"general@1.0.0", "bank@1.0.0"}}
	deps.Questions.(*memQuestions).items["paysim"].Result.Questions[0] = business.Fact{Kind: "relation", Dataset: "paysim", Columns: []string{"isFraud", "type"},
		Finding: "Fraud is 2.5x higher for cash withdrawal."}
	_, body := serve(t, deps, http.MethodGet, "/datasets/paysim/proposals", "")
	text := fmt.Sprint(body["proposals"])
	if strings.Contains(text, "order key") || !strings.Contains(text, "install-fraud-check") || !strings.Contains(text, "the Fraud check app does") {
		t.Fatalf("proposals %s", text)
	}
}
