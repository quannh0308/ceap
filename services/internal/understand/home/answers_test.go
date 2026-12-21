package home

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

func TestPagesFollowTheColumnRoles(t *testing.T) {
	if got := FindPages(BuildFamily(olistGroup(), nil)); !got.Products || !got.Customers {
		t.Fatalf("olist pages %+v", got)
	}
	f := BuildFamily(paysimGroup(), []business.RoleTag{{Dataset: "paysim", Column: "type", Role: "category"}})
	if got := FindPages(f); got.Products || got.Customers {
		t.Fatalf("paysim pages %+v", got)
	}
}

func TestAShopFamilyHasNoAnswersAndNoFraudAction(t *testing.T) {
	x := olistFacts()
	if got := Answers(x.Family); len(got) != 0 {
		t.Fatalf("answers %+v", got)
	}
	x.Answers = []packs.Answer{{Name: "fraud", State: packs.StateCanLearn, Dataset: "olist_orders", Flag: "is_fraud"}}
	x.Installed = []string{FraudApp}
	if _, ok := fraudAction(x); ok {
		t.Fatal("an installed Fraud check app is suggested again")
	}
}

func TestALinesTableKeyedByItemIsCountedAsOrderLines(t *testing.T) {
	tb := retailGroup().Tables[0]
	tb.Key = []string{"stock_code"}
	if got := classifyByColumns(tb); got != RoleLines {
		t.Fatalf("role %s", got)
	}
}

func TestARunningCampaignWithoutContactsRunsAsATest(t *testing.T) {
	x := olistFacts()
	x.Running = map[string]bool{}
	for _, a := range SuggestActions(x) {
		if a.ID == ActionReviews {
			x.Running[a.ProgramID] = true
		}
	}
	got, _ := FindAction(SuggestActions(x), ActionReviews)
	if HasContact(x.Family) || got.State != StateRunning || got.Blocked != "" || got.Note != TestRun || got.Title != "Review campaign for products with none" {
		t.Fatalf("action %+v", got)
	}
}

func TestAnOutlierIsQualityAndNeverStandsOut(t *testing.T) {
	facts := []business.Fact{
		{Kind: "outlier", Finding: "The largest trip distance in nyc_yellow is 134,619,063; the average is 2.92."},
		{Kind: "skew", Finding: "a"}, {Kind: "outlier", Finding: "The largest tip amount is 3,950,589."}, {Kind: "relation", Finding: "b"},
		{Kind: "concentration", Finding: "c"}, {Kind: "spike", Finding: "d"},
	}
	stands, outliers := pickStandsOut(facts)
	if len(stands) != MaxStandsOut || len(outliers) != 2 {
		t.Fatalf("stands %+v outliers %+v", stands, outliers)
	}
	for _, f := range stands {
		if f.Kind == KindOutlier {
			t.Fatalf("an outlier stands out: %+v", f)
		}
	}
}

func TestAStoredFactOnANotCollectedColumnIsLeftOut(t *testing.T) {
	f := Family{Members: []Member{{Table: business.Table{Dataset: "taxi", Rows: 962_681_221, Columns: []dataset.ColumnProfile{
		{Name: "congestion_surcharge", RowCount: 962_681_221, NullCount: 962_681_191}, {Name: "extra", RowCount: 962_681_221}}}}}}
	facts := []business.Fact{{Kind: "relation", Dataset: "taxi", Columns: []string{"congestion_surcharge", "store_and_fwd_flag"}}, {Kind: "relation", Dataset: "taxi", Columns: []string{"extra", "vendor_id"}}}
	if got := dropNotCollected(f, facts); len(got) != 1 || got[0].Columns[0] != "extra" {
		t.Fatalf("kept %+v", got)
	}
}

func TestAFailedFraudModelStopsTheFraudCheckActionAndItsNote(t *testing.T) {
	x := olistFacts()
	x.Answers = []packs.Answer{{Name: "fraud", State: packs.StateCanLearn, Dataset: "olist_orders", Flag: "is_fraud", App: FraudApp, Reason: "8 are fraud. " + appNote(FraudApp)}}
	x.Failed = map[string]string{"label-olist_orders-is_fraud": "calibration"}
	MarkStopped(x.Answers, x.Failed)
	if x.Answers[0].Reason != "8 are fraud. CEAP's model of this outcome failed its checks, so no score is used and the Fraud check app holds no payment by it yet" {
		t.Fatalf("reason %q", x.Answers[0].Reason)
	}
	a, ok := fraudAction(x)
	if !ok || a.State != StateBlocked || a.Blocked == "" {
		t.Fatalf("action %+v", a)
	}
	if got := SuggestActions(x); got[0].ID == ActionFraud {
		t.Fatalf("a stopped fraud action ranks first: %+v", got[0])
	}
}

func TestCardPaymentsShowTheirOwnFraudOutcomeAndNoBankTables(t *testing.T) {
	f := Family{Nouns: map[string]string{"card_history": "card payment"},
		Labels: []business.Label{{Dataset: "card_history", Column: "is_fraud", Positive: "1", Positives: 105_740, Rows: 24_937_300}}}
	answers := []packs.Answer{
		{Name: "fraud", Entity: "transaction", State: packs.StateMissing, Reason: "needs a transaction table"},
		{Name: "cross-sell", Entity: "account", State: packs.StateMissing, Reason: "needs an account table"},
		{Name: "loan-default", Entity: "loan", State: packs.StateRefused, Reason: "read once"},
	}
	got := ShownAnswers(f, answers)
	if len(got) != 2 || got[0].Label != "The card payment is fraud" || got[0].State != packs.StateCanLearn || got[0].App != "" || got[1].Name != "loan-default" {
		t.Fatalf("shown %+v", got)
	}
	if !strings.Contains(got[0].Reason, "is_fraud marks 105,740 of 24,937,300 card payments") || got[0].Next != `Accept "Learn which card payments are fraud" under Actions` {
		t.Fatalf("fraud %+v", got[0])
	}
}
