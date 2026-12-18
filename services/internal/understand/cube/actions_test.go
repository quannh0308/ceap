package cube

import (
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestTheAskCheckReadsThePersonKeyAndTheContactColumn(t *testing.T) {
	taxi := CheckAsk(loadTable(t, "nyc_yellow"), ShapeTrip)
	if taxi.Mode != AskNone || !strings.HasPrefix(taxi.Text, "This data has no rider id. CEAP cannot message or follow one rider.") ||
		!strings.Contains(taxi.Text, "guidance by zone and hour to your system") || len(taxi.NotPossible) != 3 {
		t.Fatalf("taxi %+v", taxi)
	}
	telco := CheckAsk(loadTable(t, "ibm_telco_churn"), ShapeSnapshot)
	if telco.Mode != AskRoute || telco.PersonKey == "" || telco.Contact != "" || !strings.Contains(telco.Text, "Route action") {
		t.Fatalf("telco %+v", telco)
	}
	withMail := loadTable(t, "ibm_telco_churn")
	withMail.Columns = append(withMail.Columns, dataset.ColumnProfile{Name: "email", Type: "string", DistinctCount: 7043})
	if ask := CheckAsk(withMail, ShapeSnapshot); ask.Mode != AskPersonal || ask.Contact != "email" || !strings.Contains(ask.Text, "Ask action, with a holdout") {
		t.Fatalf("with a contact column %+v", ask)
	}
	flag := loadTable(t, "ibm_telco_churn")
	flag.Columns = append(flag.Columns, dataset.ColumnProfile{Name: "phone", Type: "string", DistinctCount: 2})
	if ask := CheckAsk(flag, ShapeSnapshot); ask.Mode != AskRoute {
		t.Fatalf("a yes or no column named phone is no contact: %+v", ask)
	}
	if ask := CheckAsk(business.Table{}, ShapeLog); ask.Mode != AskNone || strings.Contains(ask.Text, "guidance") {
		t.Fatalf("an empty table %+v", ask)
	}
}

func TestTaxiBusinessActionsLeadWithGuidanceAndShowEachLeverOnce(t *testing.T) {
	qs := askEnriched(t, loaded(SourceNeighbours, SourceWeather), nil)
	acts := BusinessActions(qs, CheckAsk(business.Table{}, ShapeTrip))
	if len(acts) < 2 {
		t.Fatalf("actions %+v", acts)
	}
	checkOncePerLever(t, qs, acts)
	g := acts[0]
	if g.Lever != ActMove || g.Kind != KindGuidance || g.Who != "you, the operator" || g.Effect != EffectUnknown || !strings.Contains(g.Next, "needs new data") ||
		!strings.Contains(g.QuestionID+" "+strings.Join(g.Evidence, " "), "guidance_test") {
		t.Fatalf("guidance action %+v", g)
	}
	for _, a := range acts {
		if a.Lever == ActSetPrice && (a.Strength != StrengthEstimated || !strings.HasPrefix(a.Effect, "Estimated from a change") || !strings.HasPrefix(a.Who, "the regulator")) {
			t.Fatalf("fee action %+v", a)
		}
	}
}

// checkOncePerLever holds that each lever shows once, ranked, under the role's goal, and reads only its own answers.
func checkOncePerLever(t *testing.T, qs Questions, acts []BusinessAction) {
	t.Helper()
	seen := map[string]bool{}
	for i := range acts {
		a := &acts[i]
		if seen[a.Lever] || a.Rank != i+1 || a.Goal != "more rides per hour" {
			t.Fatalf("action %d %+v", i, a)
		}
		seen[a.Lever] = true
		for _, id := range append([]string{a.QuestionID}, a.Evidence...) {
			if q := asked(t, qs, id).Question; q.Readiness == NeedsEnrichment || q.Lever != a.Lever {
				t.Fatalf("action %s reads %s, %+v", a.ID, id, q)
			}
		}
	}
}

func TestAnAnswerThatStillNeedsOutsideDataMakesNoAction(t *testing.T) {
	qs := askEnriched(t, nil, nil)
	for _, a := range BusinessActions(qs, AskCheck{}) {
		for _, id := range append([]string{a.QuestionID}, a.Evidence...) {
			if asked(t, qs, id).Question.Readiness == NeedsEnrichment {
				t.Fatalf("action %s leads with %s, which needs enrichment", a.ID, id)
			}
		}
	}
}

func TestATaxiModelFeedsNoActionAndSaysWhyAndThatItIsWeak(t *testing.T) {
	m := Model{Name: "taxi-tip", Predicts: "a tip of 20% or more", Entity: "taxi ride", AUC: 0.5812, RuleAUC: 0.5346, TestRows: 105_097_379, Examples: 349_407_099}
	qs := askEnriched(t, nil, []Model{m})
	ask := CheckAsk(business.Table{}, ShapeTrip)
	acts := BusinessActions(qs, ask)
	for _, a := range acts {
		if a.QuestionID == "model_taxi-tip" || slices.Contains(a.Evidence, "model_taxi-tip") {
			t.Fatalf("a ride model folds into %+v", a)
		}
	}
	got := ModelActions(qs, acts, ask)["taxi-tip"]
	if got.Feeds != "" || !strings.HasPrefix(got.Text, "No action uses these scores: this data has no rider id") || got.Weak != WeakLabel {
		t.Fatalf("taxi model %+v", got)
	}
}

func TestAFraudModelLeadsAReviewActionWithinTheAlertBudget(t *testing.T) {
	model := Asked{Question: Question{ID: "model_fraud", Method: MethodModel, Readiness: ReadyNow, Slots: map[string]string{"model": "fraud"}, Lever: ActReview,
		Actionability: 1, Score: 0.3, Goal: "catch the risky transactions"}, Answer: Answer{Strength: StrengthObserved, Numbers: map[string]float64{"auc": 0.6}, Text: "The fraud model ranks transactions."}}
	qs := Questions{Shape: ShapeTransaction, Role: "risk_lead", Roles: Roles(ShapeTransaction), Goals: []string{"catch the risky transactions"}, Asked: []Asked{model}}
	acts := BusinessActions(qs, AskCheck{Mode: AskRoute})
	if len(acts) != 1 || acts[0].Kind != KindReview || !strings.Contains(acts[0].Title, "fraud model ranks highest, within the daily alert budget") ||
		acts[0].Weak != WeakLabel || acts[0].Who != "you, the risk lead" {
		t.Fatalf("fraud actions %+v", acts)
	}
	got := ModelActions(qs, acts, AskCheck{Mode: AskRoute})["fraud"]
	if got.FeedsID != acts[0].ID || !strings.HasPrefix(got.Text, "Feeds the business action") {
		t.Fatalf("fraud model %+v", got)
	}
}
