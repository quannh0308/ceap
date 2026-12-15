package brief

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/home"
)

func TestCheckBaseRateRefusesLabelsWithTooFewOfOneClass(t *testing.T) {
	cases := []struct {
		pos, ex int64
		state   string
		reason  string
	}{
		{98673, 99441, OutcomeCannotLearn, "too few negatives to learn from: 98,673 positives in 99,441 examples, base rate 99.2%"},
		{57, 6000, OutcomeCannotLearn, "too few positives to learn from: 57 positives in 6,000 examples, base rate 0.9%"},
		{76120, 99441, OutcomeLearnable, ""},
		{95, 100, OutcomeLearnable, ""},
	}
	for _, c := range cases {
		o := CheckBaseRate(Outcome{State: OutcomeLearnable, Examples: c.ex, Positives: c.pos})
		if o.State != c.state || o.Reason != c.reason {
			t.Fatalf("%d of %d = %+v", c.pos, c.ex, o)
		}
	}
	if o := CheckBaseRate(Outcome{State: OutcomeBuiltIn, Examples: 100, Positives: 99}); o.State != OutcomeBuiltIn {
		t.Fatalf("built-in outcomes are judged by the models, got %+v", o)
	}
}

func retail(from, to string) home.Family {
	at := col("invoice_date", "timestamp")
	at.Min, at.Max = &from, &to
	t := business.Table{Dataset: "online_retail", Version: 1, Columns: []dataset.ColumnProfile{col("invoice", "string"), at, col("customer_id", "string")}}
	return home.Family{ID: "online_retail", Members: []home.Member{{Table: t}}}
}

func TestRepeatReasonNamesTheTimeSpanWhenItIsShorterThanTheWindow(t *testing.T) {
	got := RepeatReason(retail("2010-12-01 08:26:00", "2011-01-31 17:00:00"), "an orders table")
	if got != "the data covers about 2 months (2010-12-01 to 2011-01-31), and a repeat order needs 180 days" {
		t.Fatal(got)
	}
	if got := RepeatReason(retail("12/1/2010 8:26", "12/20/2010 9:00"), "x"); !strings.HasPrefix(got, "the data covers 20 days") {
		t.Fatal(got)
	}
	if got := RepeatReason(retail("2010-01-01", "2011-06-01"), "an orders table"); got != "needs an orders table" {
		t.Fatal(got)
	}
	if got := RepeatReason(olist(), "an orders table"); got != "needs an orders table" {
		t.Fatal(got)
	}
	g, ok := segmentGoal(retail("2010-12-01", "2011-01-31"), []business.Fact{{Kind: "segment", Finding: "By recency, frequency and spend in fifths."}})
	if !ok || !strings.Contains(g.Outcome.Reason, "about 2 months") || g.Facts[0] != "By recency, frequency and spend in fifths." {
		t.Fatalf("segment goal = %+v", g)
	}
}

func TestABriefFlagGoalMergesWithCEAPsFlagGoal(t *testing.T) {
	ps := paysim()
	facts := []business.Fact{{Kind: "relation", Dataset: "paysim", Columns: []string{"is_fraud", "type"}, Finding: "Fraud is higher for CASH_OUT."}}
	data := DataGoals(ps, brain.PlanOutcomes(ps), facts, nil)
	if data[0].Title != "Catch more fraud" {
		t.Fatalf("title = %q", data[0].Title)
	}
	fromBrief := Goal{ID: "goal-catch-more-fraud", Title: "Catch more fraud, meaning rows with is_fraud = 1", Source: SourceBrief, Columns: []string{"", "is_fraud"},
		Outcome: Outcome{Name: "goal-catch-more-fraud", State: OutcomeCannotLearn, Reason: NoOrderKey}}
	got := MergeGoals([]Goal{fromBrief}, data)
	if len(got) != 1 || got[0].Source != SourceBoth || got[0].Title != "Catch more fraud" || got[0].Facts[0] != "Fraud is higher for CASH_OUT." {
		t.Fatalf("merged = %+v", got)
	}
}

func TestALabelWithTooFewNegativesFallsBackToTheBuiltInOutcome(t *testing.T) {
	f := olist()
	b := Goal{ID: "goal-more-reviews", Title: "More reviews on products with none", Source: SourceBrief, Act: ActReview,
		Outcome: Outcome{Name: "goal-more-reviews", State: OutcomeLearnable, Examples: 99441, Positives: 98673, Spec: &Label{Table: "olist_order_reviews", Condition: `"order_id" IS NOT NULL`, Key: "order_id"}}}
	got := MergeGoals([]Goal{b}, DataGoals(f, brain.PlanOutcomes(f), olistFacts(), olistActions()))
	g := got[0]
	if g.Outcome.Name != brain.ReviewText || !strings.Contains(g.Assumptions[0], "too few negatives to learn from") {
		t.Fatalf("goal = %+v", g)
	}
	if w := LabelWords(b.Outcome); w != "orders with any row in olist_order_reviews (order_id is set)" {
		t.Fatal(w)
	}
}

func TestEachGoalGetsItsOwnExpectedResultAndAcceptSaysWhatItStarts(t *testing.T) {
	f := olist()
	limits := []Claim{{Kind: KindLimit, Sentence: "Ask weekly at most.", Setting: "cadence", Value: "weekly"}}
	good := Goal{ID: "goal-good", Title: "More good reviews", Source: SourceBrief, Act: ActReview,
		Outcome: Outcome{Name: "goal-good", State: OutcomeLearnable, Examples: 99441, Positives: 76120, Spec: &Label{Table: "olist_order_reviews", Key: "order_id"}}}
	review := Goal{ID: "more-reviews", Title: "More reviews on products with none", Source: SourceData, Act: ActReview, Outcome: Outcome{Name: brain.ReviewText, State: OutcomeBuiltIn}}
	fill := Goal{ID: "complete-data", Title: "Fill the empty columns", Act: ActDataRequest, Outcome: Outcome{State: OutcomeCannotLearn}}
	fraud := Goal{ID: "catch", Title: "Catch more fraud", Outcome: Outcome{State: OutcomeCannotLearn, Reason: NoOrderKey}}
	bad := Goal{ID: "cut-bad-reviews", Title: "Fewer bad reviews", Act: ActWatch, Outcome: Outcome{Name: brain.LowScore, State: OutcomeBuiltIn}}
	st := brain.State{Models: []brain.Model{{Name: "goal-good", State: "champion", Version: 1, TrainedAt: "2026-12-15T17:00:08Z", Examples: 99433, Positives: 74976}}}
	got := Assemble(Inputs{Family: f, Brain: st, Actions: olistActions(), Claims: limits}, []Goal{review, good, fill, fraud, bad})
	r, g := got[0], got[1]
	if r.Expected.Value == nil || *r.Expected.Value != 51 || g.Expected.Value != nil || !strings.Contains(g.Expected.Text, "75.4% of orders met it (74,976 positives in 99,433 examples)") {
		t.Fatalf("expected %+v / %+v", r.Expected, g.Expected)
	}
	if g.Goal.Outcome.Basis != "counted by CEAP's model version 1, trained on 2026-12-15" {
		t.Fatalf("basis = %q", g.Goal.Outcome.Basis)
	}
	if r.Steps[0].Title != "Review campaign" || r.Steps[0].Note != TestRun {
		t.Fatalf("step = %+v", r.Steps[0])
	}
	checkAccept(t, got)
	if l, broken := BreaksLimit(r.Limits, "daily"); !broken || l.Text != "Ask weekly at most." {
		t.Fatal("daily breaks a weekly limit")
	}
	if _, broken := BreaksLimit(r.Limits, "weekly"); broken {
		t.Fatal("weekly keeps a weekly limit")
	}
}

func checkAccept(t *testing.T, got []Proposal) {
	t.Helper()
	r, g, fl, fr, bd := got[0], got[1], got[2], got[3], got[4]
	if !r.Accept.Enabled || r.Accept.Text != "Accept starts: Review campaign, weekly, 600 people, "+TestRun+"." {
		t.Fatalf("accept = %+v", r.Accept)
	}
	if len(r.Shared) != 1 || r.Shared[0] != "More good reviews" || len(g.Shared) != 1 {
		t.Fatalf("shared %v %v", r.Shared, g.Shared)
	}
	if fr.Accept.Enabled || fr.Accept.Text != "Nothing to start yet: "+NoOrderKey+"." {
		t.Fatalf("fraud accept = %+v", fr.Accept)
	}
	if !bd.Accept.Enabled || !strings.Contains(bd.Accept.Text, "starts nothing") || !strings.Contains(bd.Summary, "CEAP suggests: watch open orders") {
		t.Fatalf("check accept = %+v summary %q", bd.Accept, bd.Summary)
	}
	if !r.Limits[0].Applies || fl.Limits[0].Applies || bd.Limits[0].Applies {
		t.Fatalf("applies %+v %+v %+v", r.Limits, fl.Limits, bd.Limits)
	}
}

func TestPickFactsUsesStatementsAndDropsNearCopies(t *testing.T) {
	facts := []business.Fact{
		{Kind: "relation", Columns: []string{"review_score", "order_purchase_timestamp", "order_delivered_customer_date"}, Question: "Why?", Finding: "From purchase: 21.3 at 1 and 10.7 at 5."},
		{Kind: "relation", Columns: []string{"review_score", "order_approved_at", "order_delivered_customer_date"}, Question: "Why again?", Finding: "From approval: 20.8 at 1 and 10.2 at 5."},
		{Kind: "relation", Columns: []string{"review_score", "price"}, Question: "Price?"},
	}
	got := pickFacts(facts, "relation", "review_score")
	if len(got) != 2 || got[0] != "From purchase: 21.3 at 1 and 10.7 at 5." || got[1] != "Price?" {
		t.Fatalf("facts = %v", got)
	}
}

func TestPlainGoalDropsTheDefinitionAfterTheGoal(t *testing.T) {
	cases := [][2]string{
		{"We want to catch more fraud, meaning rows with is_fraud = 1.", "catch more fraud"},
		{"More good reviews: an order counts when it gets one", "More good reviews"},
		{"More repeat customers", "More repeat customers"},
	}
	for _, c := range cases {
		if got := plainGoal(c[0]); got != c[1] {
			t.Fatalf("%q = %q", c[0], got)
		}
	}
}

func TestAcceptOnARunningCampaignStartsNothingNew(t *testing.T) {
	p := Proposal{Steps: []Step{{ID: "campaign-reviews", Title: "Review campaign", Kind: home.KindCampaign, Cadence: "weekly", Count: 135, Unit: "people", State: home.StateRunning}}}
	got := acceptText(p, CampaignSettings{})
	if !got.Enabled || got.Text != "Accept records your decision and starts nothing new. Already running: Review campaign, weekly, 135 people." {
		t.Fatalf("accept = %+v", got)
	}
}

func TestFlagFactsSayHowManyTimesAsCommon(t *testing.T) {
	x := business.Fact{Finding: `Average is fraud is 0.0283 for type "CASH_OUT" (1,060 rows) against 0.0114 over all paysim rows.`}
	if got := flagFact(&x, "is_fraud"); got != `Fraud is 2.5 times as common for type "CASH_OUT": 2.8% of 1,060 rows, against 1.1% over all paysim rows.` {
		t.Fatal(got)
	}
	y := business.Fact{Question: "Why?"}
	if got := flagFact(&y, "is_fraud"); got != "Why?" {
		t.Fatal(got)
	}
	z := business.Fact{Finding: `Average is fraud is 0.5 for type "A" (3 rows) against 0 over all t rows.`}
	if got := flagFact(&z, "is_fraud"); got != z.Finding {
		t.Fatal(got)
	}
}
