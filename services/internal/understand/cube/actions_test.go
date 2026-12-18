package cube

import (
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
	seen := map[string]bool{}
	for i, a := range acts {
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
