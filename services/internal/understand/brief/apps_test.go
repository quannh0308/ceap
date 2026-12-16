package brief

import (
	"strings"
	"testing"

	rootpacks "github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

func bankPaysim(t *testing.T) home.Family {
	t.Helper()
	all, err := packs.Load(rootpacks.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := packs.Resolve(all, []string{"general@1.0.0", "bank@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	fraud := col("is_fraud", "bigint")
	fraud.DistinctCount, fraud.Min, fraud.Max = 2, ptr("0"), ptr("1")
	tb := business.Table{Dataset: "paysim", Version: 1, Rows: 5000, Columns: []dataset.ColumnProfile{col("step", "bigint"), col("type", "string"),
		col("amount", "double"), col("name_orig", "string"), fraud}}
	return home.BuildFamily(business.Group{Main: "paysim", Tables: []business.Table{tb}, Packs: active}, nil)
}

func TestAFraudGoalPointsAtTheFraudCheckApp(t *testing.T) {
	f := bankPaysim(t)
	goals := []Goal{
		{ID: "goal-catch-more-fraud", Columns: []string{"", "is_fraud"}, Claims: []string{"c2"}, Outcome: Outcome{State: OutcomeCannotLearn, Reason: NoOrderKey, Examples: 5000, Positives: 57}},
		{ID: "big-amounts", Columns: []string{"amount"}, Outcome: Outcome{State: OutcomeCannotLearn, Reason: NoOrderKey}},
	}
	r := LinkRead(f, Read{Goals: goals, Claims: []Claim{{ID: "c2", Kind: KindGoal, Check: Check{Template: TemplateOutcome, Result: CannotTest, Detail: NoOrderKey}}}})
	got := r.Goals
	if got[0].Act != ActApp || got[0].Outcome.App != "fraud-check" || !strings.Contains(got[0].Outcome.Reason, "the Fraud check app does") {
		t.Fatalf("fraud goal %+v", got[0])
	}
	if got[1].Outcome.Reason != NoLearner {
		t.Fatalf("amount goal %+v", got[1])
	}
	if c := r.Claims[0].Check; c.Result != Confirmed || !strings.Contains(c.Detail, "57 positives in 5,000 examples") || strings.Contains(c.Detail, "order") {
		t.Fatalf("claim check %+v", c)
	}
	install := home.Action{ID: home.ActionFraud, Kind: home.KindProgram, Link: "/apps/fraud-check", Title: "Hold risky cash withdrawals: install Fraud check", Count: 5000}
	p := Assemble(Inputs{Family: f, Actions: []home.Action{install}}, got[:1])[0]
	if len(p.Steps) != 1 || p.Steps[0].ID != home.ActionFraud || len(p.Risks) != 0 || strings.Contains(p.Expected.Text+p.Accept.Text, "order") {
		t.Fatalf("proposal %+v", p)
	}
}
