package brief

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var now = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func col(name, typ string) dataset.ColumnProfile {
	c := dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: 100}
	if typ == "double" {
		c.Mean = ptr(1.0)
	}
	return c
}

func olist() home.Family {
	tables := []business.Table{
		{Dataset: "olist_orders_full", Version: 1, Columns: []dataset.ColumnProfile{col("order_id", "string"), col("customer_id", "string"),
			col("order_status", "string"), col("order_purchase_timestamp", "timestamp"), col("order_delivered_customer_date", "timestamp"),
			col("order_estimated_delivery_date", "timestamp")}},
		{Dataset: "olist_order_reviews", Version: 2, Columns: []dataset.ColumnProfile{col("order_id", "string"), col("review_score", "double"),
			col("review_comment_message", "string"), col("review_creation_date", "timestamp")}},
		{Dataset: "olist_customers", Version: 1, Columns: []dataset.ColumnProfile{col("customer_id", "string"), col("customer_unique_id", "string"), col("customer_state", "string")}},
		{Dataset: "olist_order_items", Version: 1, Columns: []dataset.ColumnProfile{col("order_id", "string"), col("product_id", "string"), col("price", "double"), col("freight_value", "double")}},
	}
	f := home.Family{ID: "olist_orders_full", Shop: home.Shop{Orders: "olist_orders_full", Reviews: "olist_order_reviews", People: "olist_customers",
		Lines: "olist_order_items", OrderKey: "order_id", Buyer: "customer_id", OrderedAt: "order_purchase_timestamp",
		DeliveredAt: "order_delivered_customer_date", Item: "product_id", Amount: "price", PeopleKey: "customer_id", Person: "customer_unique_id",
		Region: "customer_state", Score: "review_score"}}
	for _, t := range tables {
		f.Members = append(f.Members, home.Member{Table: t})
	}
	return f
}

func paysim() home.Family {
	fraud := col("is_fraud", "bigint")
	fraud.DistinctCount, fraud.Min, fraud.Max = 2, ptr("0"), ptr("1")
	t := business.Table{Dataset: "paysim", Version: 3, Columns: []dataset.ColumnProfile{col("type", "string"), col("amount", "double"),
		fraud, col("is_flagged_fraud", "bigint")}}
	return home.Family{ID: "paysim", Members: []home.Member{{Table: t}}, Tags: []business.RoleTag{{Dataset: "paysim", Column: "is_flagged_fraud", Role: "flag"}}}
}

type fakeQueries struct {
	rows map[string][]string
	sqls []string
	err  error
}

func (f *fakeQueries) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	f.sqls = append(f.sqls, sql)
	if f.err != nil {
		return nil, f.err
	}
	for part, row := range f.rows {
		if strings.Contains(sql, part) {
			return []readout.Row{row}, nil
		}
	}
	return nil, nil
}

type fakeBlobs struct{ items map[string][]byte }

func (f *fakeBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	if f.items == nil {
		f.items = map[string][]byte{}
	}
	f.items[pk+"/"+sk] = body
	return nil
}

func (f *fakeBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	body, found = f.items[pk+"/"+sk]
	return body, found, nil
}

type fakeReader struct {
	claims []Claim
	err    error
}

func (f fakeReader) ReadClaims(_ context.Context, text string, fam home.Family) ([]Claim, error) {
	return ValidateClaims(text, fam, f.claims), f.err
}

const olistBrief = "customer_id is one person. We want more reviews on products with none. Ask weekly at most."

func olistClaims() []Claim {
	return []Claim{
		{Kind: KindDefinition, Text: "customer_id is one person", Sentence: "customer_id is one person.", Template: TemplateIdentity, Table: "olist_customers", Column: "customer_id"},
		{Kind: KindGoal, Text: "more reviews on products with none", Sentence: "We want more reviews on products with none", Outcome: brain.ReviewText, Act: ActReview},
		{Kind: KindLimit, Sentence: "Ask weekly at most.", Setting: "cadence", Value: "weekly"},
	}
}

func TestValidateClaimsDropsWhatTheBriefOrTheFamilyLacks(t *testing.T) {
	f := olist()
	in := append(olistClaims(),
		Claim{Kind: KindDefinition, Sentence: "not in the brief", Template: TemplateIdentity, Table: "olist_customers", Column: "customer_id"},
		Claim{Kind: KindDefinition, Sentence: "customer_id is one person", Template: TemplateIdentity, Table: "missing_table", Column: "customer_id"},
		Claim{Kind: KindDefinition, Sentence: "customer_id is one person", Template: TemplateIdentity, Table: "olist_customers", Column: "shoe_size"},
		Claim{Kind: "wish", Sentence: "Ask weekly at most."},
		Claim{Kind: KindLimit, Sentence: "Ask weekly at most.", Setting: "mood"},
	)
	got := ValidateClaims(olistBrief, f, in)
	if len(got) != 4 {
		t.Fatalf("kept %d claims: %+v", len(got), got)
	}
	if got[0].ID != "c1" || got[0].Against != "customer_unique_id" {
		t.Fatalf("identity claim = %+v", got[0])
	}
	if got[1].Template != TemplateOutcome || got[3].Setting != TemplateNone {
		t.Fatalf("goal %+v limit %+v", got[1], got[3])
	}
}

func TestParseClaimsReadsTheJSONReply(t *testing.T) {
	reply := "Here: {\"claims\": [{\"kind\": \"limit\", \"sentence\": \"Ask weekly.\", \"setting\": \"cadence\", \"value\": \"weekly\"}, {\"kind\": \"goal\", \"text\": \"x\", \"horizon_days\": 900, \"value\": 5}]}"
	got := ParseClaims(reply)
	if len(got) != 2 || got[0].Value != "weekly" || got[1].Value != "5" || got[1].HorizonDays != 900 {
		t.Fatalf("claims = %+v", got)
	}
	if ParseClaims("no json") != nil {
		t.Fatal("a reply without JSON must give no claims")
	}
	if c := shapeGoal(got[1]); c.HorizonDays != maxHorizon {
		t.Fatalf("horizon = %d", c.HorizonDays)
	}
}

func TestBuildPromptNamesTablesRolesAndTheBrief(t *testing.T) {
	f := paysim()
	p := BuildPrompt("fraud is rare", f)
	for _, want := range []string{"Table paysim: type (string)", "is_flagged_fraud (bigint, role flag)", "fraud is rare", brain.Repurchase} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt lacks %q", want)
		}
	}
}

func TestIdentityCheckContradictsOneIdPerPerson(t *testing.T) {
	f := olist()
	c := ValidateClaims(olistBrief, f, olistClaims())[0]
	q := &fakeQueries{rows: map[string][]string{"count(DISTINCT": {"99441", "99441", "96096"}}}
	got := CheckDefinition(context.Background(), q, f, c)
	if got.Result != Contradicted || !strings.Contains(got.Detail, "99,441 customer_id values belong to 96,096 customer_unique_id values") {
		t.Fatalf("check = %+v", got)
	}
	if !strings.Contains(got.SQL, `"ds_olist_customers" WHERE _dataset_version = 1`) || len(got.Numbers) != 3 {
		t.Fatalf("sql %s numbers %v", got.SQL, got.Numbers)
	}
	q.rows = map[string][]string{"count(DISTINCT": {"99441", "96096", "96096"}}
	if got := CheckDefinition(context.Background(), q, f, Claim{Template: TemplateIdentity, Table: "olist_customers", Column: "customer_unique_id", Against: "customer_unique_id"}); got.Result != Confirmed {
		t.Fatalf("matching counts = %+v", got)
	}
	if got := judgeIdentity(Claim{Column: "order_id"}, 10, 4, 10); got.Result != Contradicted || !strings.Contains(got.Detail, "only 4") {
		t.Fatalf("fewer ids = %+v", got)
	}
}

func TestRuleCheckCountsTheRowsThatBreakIt(t *testing.T) {
	f := paysim()
	c := Claim{Kind: KindDefinition, Template: TemplateRule, Table: "paysim", Scope: `"is_fraud" = 1`, Condition: `"is_flagged_fraud" = 1`}
	q := &fakeQueries{rows: map[string][]string{"CASE WHEN": {"8213", "8197"}}}
	got := CheckDefinition(context.Background(), q, f, c)
	if got.Result != Contradicted || got.Detail != "does not hold on 8,197 of 8,213 rows (99.8%)" {
		t.Fatalf("check = %+v", got)
	}
	q.rows = map[string][]string{"CASE WHEN": {"10", "0"}}
	if got := CheckDefinition(context.Background(), q, f, c); got.Result != Confirmed {
		t.Fatalf("no breaking rows = %+v", got)
	}
	q.rows = map[string][]string{"CASE WHEN": {"0", "0"}}
	if got := CheckDefinition(context.Background(), q, f, c); got.Result != CannotTest {
		t.Fatalf("empty scope = %+v", got)
	}
}

func TestChecksThatCannotRunSayWhy(t *testing.T) {
	f := paysim()
	tests := []struct {
		name string
		c    Claim
		q    *fakeQueries
		want string
	}{
		{"bad condition", Claim{Template: TemplateRule, Table: "paysim", Condition: "drop_table(1) = 1"}, &fakeQueries{}, "not one CEAP can run"},
		{"bad scope", Claim{Template: TemplateRule, Table: "paysim", Condition: `"amount" > 0`, Scope: "secret = 1"}, &fakeQueries{}, "not one CEAP can run"},
		{"no template", Claim{Template: TemplateNone, Table: "paysim"}, &fakeQueries{}, "no check template"},
		{"query fails", Claim{Template: TemplateIdentity, Table: "paysim", Column: "type"}, &fakeQueries{err: errors.New("athena down")}, "athena down"},
		{"no rows", Claim{Template: TemplateIdentity, Table: "paysim", Column: "type"}, &fakeQueries{}, "no numbers"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckDefinition(context.Background(), tc.q, f, tc.c)
			if got.Result != CannotTest || !strings.Contains(got.Detail, tc.want) {
				t.Fatalf("check = %+v", got)
			}
		})
	}
}

func TestPinnedToNeedsEveryTableAtItsVersion(t *testing.T) {
	v := map[string]int{"a": 1, "b": 2}
	if err := PinnedTo(`SELECT 1 FROM (SELECT * FROM "ds_a" WHERE _dataset_version = 1) x JOIN (SELECT * FROM "ds_b" WHERE _dataset_version = 2) y`, v); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`SELECT 1 FROM "ds_a"`, `SELECT * FROM "ds_a" WHERE _dataset_version = 2`, `SELECT * FROM "ds_c" WHERE _dataset_version = 1`, "SELECT 1"} {
		if err := PinnedTo(sql, v); !errors.Is(err, ErrNotPinned) {
			t.Fatalf("%s: err = %v", sql, err)
		}
	}
}

func TestGoalLabelPassesTheValidatorThePinAndTheLeakScreen(t *testing.T) {
	f := olist()
	p := brain.PlanOutcomes(f)
	c := Claim{Kind: KindGoal, Text: "Any review within 30 days", Table: "olist_order_reviews", Condition: `"review_score" IS NOT NULL`, HorizonDays: 30}
	l, sql, err := BuildLabel(f, p, c)
	if err != nil || l.Key != "order_id" || l.Time != "review_creation_date" || l.Version != 2 {
		t.Fatalf("label %+v err %v", l, err)
	}
	if !strings.Contains(sql, "LEFT JOIN") {
		t.Fatalf("sql = %s", sql)
	}
	leak := Claim{Kind: KindGoal, Text: "late", Table: "olist_orders_full", Condition: `"order_delivered_customer_date" > "order_estimated_delivery_date"`}
	if _, _, err := BuildLabel(f, p, leak); !errors.Is(err, ErrLeak) {
		t.Fatalf("leak err = %v", err)
	}
	if _, _, err := BuildLabel(f, p, Claim{Table: "olist_order_reviews", Condition: "1 = 1; DROP"}); err == nil {
		t.Fatal("a bad condition must fail")
	}
	if _, _, err := BuildLabel(f, p, Claim{Table: "nope", Condition: "x = 1"}); err == nil {
		t.Fatal("an unknown table must fail")
	}
}

func TestBuildOutcomeCountsTheLabelAndSaysWhetherTheBrainCanLearnIt(t *testing.T) {
	f := olist()
	p := brain.PlanOutcomes(f)
	q := &fakeQueries{rows: map[string][]string{"LEFT JOIN": {"99441", "98673"}}}
	c := Claim{Kind: KindGoal, Text: "Any review", Table: "olist_order_reviews", Condition: `"review_score" IS NOT NULL`}
	o := BuildOutcome(context.Background(), q, f, p, c)
	if o.State != OutcomeCannotLearn || o.Reason != "too few negatives to learn from: 98,673 positives in 99,441 examples, base rate 99.2%" {
		t.Fatalf("base rate above 95%% = %+v", o)
	}
	if d := goalCheck(o).Detail; goalCheck(o).Result != CannotTest || !strings.HasPrefix(d, "the label counts orders with any row in olist_order_reviews (review_score is set); too few negatives") {
		t.Fatalf("check = %+v", goalCheck(o))
	}
	q.rows = map[string][]string{"LEFT JOIN": {"99441", "76120"}}
	o = BuildOutcome(context.Background(), q, f, p, c)
	if o.State != OutcomeLearnable || o.Name != "goal-any-review" || o.Examples != 99441 || o.Spec == nil || o.Spec.HorizonDays != DefaultHorizon {
		t.Fatalf("outcome = %+v", o)
	}
	q.rows = map[string][]string{"LEFT JOIN": {"100", "3"}}
	if o := BuildOutcome(context.Background(), q, f, p, c); o.State != OutcomeFailed || !strings.Contains(o.Reason, "3 positives") {
		t.Fatalf("few positives = %+v", o)
	}
	q.rows = nil
	if o := BuildOutcome(context.Background(), q, f, p, c); o.State != OutcomeFailed {
		t.Fatalf("no counts = %+v", o)
	}
	ps := paysim()
	q.rows = map[string][]string{"sum(CASE": {"6362620", "8213"}}
	fraud := Claim{Kind: KindGoal, Text: "Catch fraud", Table: "paysim", Condition: `"is_fraud" = 1`}
	if o := BuildOutcome(context.Background(), q, ps, brain.PlanOutcomes(ps), fraud); o.State != OutcomeCannotLearn || o.Positives != 8213 {
		t.Fatalf("paysim = %+v", o)
	}
	if o := BuildOutcome(context.Background(), q, ps, brain.PlanOutcomes(ps), Claim{Outcome: brain.Repurchase}); o.State != OutcomeCannotLearn {
		t.Fatalf("built-in without roles = %+v", o)
	}
	if o := BuildOutcome(context.Background(), q, f, p, Claim{Outcome: brain.ReviewText}); o.State != OutcomeBuiltIn {
		t.Fatalf("built-in = %+v", o)
	}
}

func olistActions() []home.Action {
	return []home.Action{
		{ID: home.ActionContact, Kind: home.KindDataRequest, Title: "Add a contact column"},
		{ID: "watch-late-orders", Kind: "check", Title: "Watch open orders at risk", Count: 1200, ExpectedValue: ptr(31.1), Decider: "model", OutcomeUnit: "bad reviews"},
		{ID: "segment-at_risk", Kind: home.KindProgram, Title: "Weekly win-back list", Count: 9000},
		{ID: "request-olist_products", Kind: home.KindDataRequest, Title: "Ask the source owner to fill 4 product columns", Count: 610},
		{ID: "campaign-reviews", Kind: home.KindCampaign, Title: "Daily review campaign", Cadence: "daily", Count: 600, Unit: "people", ExpectedValue: ptr(51.4), Decider: "model", OutcomeUnit: "written reviews", State: home.StateBlocked},
	}
}

func olistFacts() []business.Fact {
	return []business.Fact{
		{Kind: "relation", Columns: []string{"review_score", "order_purchase_timestamp"}, Question: "Why do rows with review score 1 take 21.3 days?"},
		{Kind: "target", Columns: []string{"product_id", "customer_id"}, Question: "Who could review the 162 product id values that have no review yet?"},
		{Kind: "repeat", Columns: []string{"customer_unique_id"}, Question: "Who are the 2,997 customer unique id values that appear more than once?"},
	}
}

func TestDataGoalsComeFromOutcomesAndFactsRankedByValue(t *testing.T) {
	f := olist()
	goals := DataGoals(f, brain.PlanOutcomes(f), olistFacts(), olistActions())
	ids := make([]string, len(goals))
	for i, g := range goals {
		ids[i] = g.ID
		if g.Source != SourceData || len(g.Assumptions) == 0 {
			t.Fatalf("goal %+v", g)
		}
	}
	if strings.Join(ids, ",") != "more-reviews,cut-bad-reviews,more-repeat-buyers,complete-data" {
		t.Fatalf("goals = %v", ids)
	}
	if goals[0].Facts[0] != olistFacts()[1].Question {
		t.Fatalf("facts = %v", goals[0].Facts)
	}
	ps := paysim()
	facts := []business.Fact{{Kind: "relation", Dataset: "paysim", Columns: []string{"is_fraud", "type"}, Question: "Why is is fraud 2.5x higher?"},
		{Kind: "relation", Dataset: "paysim", Columns: []string{"is_fraud", "amount"}}, {Kind: "relation", Dataset: "paysim", Columns: []string{"amount"}},
		{Kind: "relation", Dataset: "paysim", Columns: []string{"is_flagged_fraud"}}, {Kind: "relation", Dataset: "paysim", Columns: []string{"nope"}}}
	got := DataGoals(ps, brain.PlanOutcomes(ps), facts, nil)
	if len(got) != 2 || got[0].ID != "catch-is-fraud" || got[0].Outcome.State != OutcomeCannotLearn {
		t.Fatalf("paysim goals = %+v", got)
	}
	ps.Labels = []business.Label{{Dataset: "paysim", Column: "is_fraud", Positive: "1", Positives: 57, Rows: 5000, Rule: "is_flagged_fraud"}}
	labeled := DataGoals(ps, brain.PlanOutcomes(ps), facts, nil)
	if labeled[0].ID != "learn-is-fraud" || labeled[0].Outcome.Positives != 57 || !strings.Contains(strings.Join(labeled[0].Assumptions, " "), "is_flagged_fraud is the source's own rule flag") ||
		slices.ContainsFunc(labeled, func(g Goal) bool { return g.ID == "catch-is-fraud" || g.ID == "catch-is-flagged-fraud" }) {
		t.Fatalf("label goals = %+v", labeled)
	}
	retail := home.Family{ID: "online_retail"}
	seg := DataGoals(retail, brain.PlanOutcomes(retail), []business.Fact{{Kind: "segment", Question: "Which of the 340 customer id values are champions?"}}, nil)
	if len(seg) != 1 || seg[0].Act != ActWinBack {
		t.Fatalf("segment goal = %+v", seg)
	}
}

func TestBriefGoalsComeFirstThenAtMostTwoOfCEAPs(t *testing.T) {
	f := olist()
	data := DataGoals(f, brain.PlanOutcomes(f), olistFacts(), olistActions())
	review := GoalOf(Claim{ID: "c2", Text: "more reviews on products with none", Act: ActReview}, Outcome{Name: brain.ReviewText, State: OutcomeBuiltIn}, f)
	failed := GoalOf(Claim{ID: "c4", Text: "fewer returns"}, Outcome{Name: "goal-fewer-returns", State: OutcomeFailed, Reason: "no table"}, f)
	got := MergeGoals([]Goal{failed, review}, data)
	if len(got) != 4 || got[0].ID != "more-reviews-on-products-with-none" || got[0].Source != SourceBoth || got[3].ID != "goal-fewer-returns" {
		t.Fatalf("merged = %+v", got)
	}
	if got[1].Source != SourceData || got[2].Source != SourceData || len(got[0].Facts) == 0 {
		t.Fatalf("merged = %+v", got)
	}
	if out := MergeGoals(nil, data); len(out) != len(data) {
		t.Fatal("data-only mode keeps CEAP's goals")
	}
}

func TestReadLimitsMapsSettingsCEAPCanEnforce(t *testing.T) {
	claims := []Claim{
		{Kind: KindLimit, Sentence: "weekly at most", Setting: "cadence", Value: "Weekly"},
		{Kind: KindLimit, Sentence: "keep 20% back", Setting: "holdout", Value: "20%"},
		{Kind: KindLimit, Sentence: "once a quarter", Setting: "cooldown", Value: "90 days"},
		{Kind: KindLimit, Sentence: "budget 200", Setting: "budget", Value: "200"},
		{Kind: KindLimit, Sentence: "hourly", Setting: "cadence", Value: "hourly"},
		{Kind: KindLimit, Sentence: "tiny holdout", Setting: "holdout", Value: "0.01"},
		{Kind: KindLimit, Sentence: "cool", Setting: "cooldown", Value: "soon"},
		{Kind: KindDefinition},
	}
	got := ReadLimits(claims)
	enforced := []bool{true, true, true, false, false, false, false}
	for i, l := range got {
		if l.Enforced != enforced[i] || l.Reason == "" {
			t.Fatalf("limit %d = %+v", i, l)
		}
	}
	s := Settings(got)
	if s.Cadence != "weekly" || s.Holdout != 0.2 || s.CooldownDays != 90 {
		t.Fatalf("settings = %+v", s)
	}
}

func TestAssembleBuildsOneProposalPerGoal(t *testing.T) {
	f := olist()
	claims := ValidateClaims(olistBrief, f, olistClaims())
	claims[0].Check = Check{Result: Contradicted, Detail: "99,441 customer_id values belong to 96,096 customer_unique_id values"}
	claims = append(claims, Claim{ID: "c4", Kind: KindDefinition, Sentence: "reviews are honest", Check: Check{Result: CannotTest}},
		Claim{ID: "c5", Kind: KindLimit, Sentence: "budget 200", Setting: "budget", Value: "200"})
	review := GoalOf(claims[1], Outcome{Name: brain.ReviewText, State: OutcomeBuiltIn}, f)
	goals := MergeGoals([]Goal{review}, DataGoals(f, brain.PlanOutcomes(f), olistFacts(), olistActions()))
	st := brain.State{Models: []brain.Model{{Name: brain.Repurchase, State: "rejected", Examples: 300, Decider: "rule", Scores: &brain.Scores{}}}}
	rec := map[string]Record{"cut-bad-reviews": {State: ProposalRejected}}
	got := Assemble(Inputs{Family: f, Brain: st, Actions: olistActions(), Claims: claims, Records: rec}, goals)
	if len(got) != 3 {
		t.Fatalf("proposals = %d", len(got))
	}
	p := got[0]
	if p.Steps[0].Cadence != "weekly" || p.Expected.Decider != "model" || *p.Expected.Value != 51 || p.State != ProposalOpen {
		t.Fatalf("review proposal = %+v", p)
	}
	if p.Steps[0].Note != TestRun || strings.Contains(strings.Join(p.Risks, " "), "No contact column") || len(p.Questions) != 2 {
		t.Fatalf("risks %v questions %v", p.Risks, p.Questions)
	}
	if !strings.Contains(p.Summary, "CEAP would start the review campaign, weekly. About 51 written reviews expected among the treated records") {
		t.Fatalf("summary = %q", p.Summary)
	}
	if got[1].State != ProposalRejected {
		t.Fatalf("stored state lost: %+v", got[1])
	}
	repeat := got[2]
	if repeat.Goal.ID != "more-repeat-buyers" || repeat.Expected.Decider != "rule" {
		t.Fatalf("repeat = %+v", repeat)
	}
	checkRepeatRisks(t, repeat, claims[0].ID)
}

func TestNoValueTextSaysWhy(t *testing.T) {
	cases := map[string]Goal{
		"cannot":   {Outcome: Outcome{State: OutcomeCannotLearn, Reason: "no orders"}},
		"learning": {Outcome: Outcome{State: OutcomeLearnable}},
		"none":     {Outcome: Outcome{State: OutcomeBuiltIn}},
	}
	for name, g := range cases {
		if noValueText(g, "", false) == "" {
			t.Fatal(name)
		}
	}
	if !strings.Contains(noValueText(Goal{Outcome: Outcome{State: OutcomeBuiltIn}}, DeciderRule, false), "simple rule") {
		t.Fatal("rule text")
	}
	o := learnedOutcome(Outcome{Name: "goal-x", State: OutcomeLearnable}, brain.State{Models: []brain.Model{{Name: "goal-x", State: "failed_checks", Reason: "negatives"}}})
	if o.State != OutcomeFailed || o.Reason != "negatives" {
		t.Fatalf("outcome = %+v", o)
	}
	o = learnedOutcome(Outcome{Name: "goal-x", State: OutcomeLearnable}, brain.State{Models: []brain.Model{{Name: "goal-x", State: "champion", Examples: 9}}})
	if o.State != OutcomeLearned || o.Examples != 9 {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestDecisionsAreStoredWithTheLastEdit(t *testing.T) {
	b := &fakeBlobs{}
	ctx := context.Background()
	if _, err := AddDecision(ctx, b, "olist", "g", Decision{Decision: DecideEdit, Cadence: "weekly", At: now}, now); err != nil {
		t.Fatal(err)
	}
	r, err := AddDecision(ctx, b, "olist", "g", Decision{Decision: DecideAccept, At: now}, now)
	if err != nil || r.State != ProposalAccepted || len(r.Decisions) != 2 {
		t.Fatalf("record %+v err %v", r, err)
	}
	if e, ok := r.LastEdit(); !ok || e.Cadence != "weekly" {
		t.Fatalf("last edit = %+v", e)
	}
	if _, ok := (Record{}).LastEdit(); ok {
		t.Fatal("no edit yet")
	}
}

func TestProcessReadsChecksAndTurnsGoalsIntoGoals(t *testing.T) {
	f := olist()
	b := &fakeBlobs{}
	ctx := context.Background()
	if _, err := AddVersion(ctx, b, f.ID, strings.Repeat("x", MaxChars+1), "", now); !errors.Is(err, ErrBadBrief) {
		t.Fatalf("long brief err = %v", err)
	}
	s, err := AddVersion(ctx, b, f.ID, olistBrief, "a person", now)
	if err != nil || s.Mode() != ModeBrief || s.Read.State != StateReading {
		t.Fatalf("stored %+v err %v", s, err)
	}
	q := &fakeQueries{rows: map[string][]string{"count(DISTINCT": {"99441", "99441", "96096"}}}
	got := Process(ctx, fakeReader{claims: olistClaims()}, q, f, s, now)
	if got.State != StateReady || len(got.Claims) != 3 || len(got.Goals) != 1 {
		t.Fatalf("read = %+v", got)
	}
	verdicts := []string{got.Claims[0].Check.Result, got.Claims[1].Check.Result, got.Claims[2].Check.Result}
	if strings.Join(verdicts, ",") != "contradicted,confirmed,confirmed" {
		t.Fatalf("verdicts = %v", verdicts)
	}
	if failed := Process(ctx, fakeReader{err: errors.New("throttled")}, q, f, s, now); failed.State != StateFailed {
		t.Fatalf("failed read = %+v", failed)
	}
	if none := Process(ctx, fakeReader{}, q, f, Stored{}, now); none.State != StateNone || (Stored{}).Mode() != ModeDataOnly {
		t.Fatalf("no brief = %+v", none)
	}
	if err := WriteStored(ctx, b, f.ID, s, now); err != nil {
		t.Fatal(err)
	}
	back, err := ReadStored(ctx, b, f.ID)
	if v, _ := back.Latest(); err != nil || v.Text != olistBrief {
		t.Fatalf("back %+v err %v", back, err)
	}
}

func TestGoalOutcomesKeepOnlyLearnableLabels(t *testing.T) {
	l := Label{Table: "t", Key: "order_id", Condition: "x = 1", HorizonDays: 30}
	goals := []Goal{{Outcome: Outcome{Name: "goal-a", State: OutcomeLearnable, Spec: &l}}, {Outcome: Outcome{Name: "goal-b", State: OutcomeFailed, Spec: &l}}, {Outcome: Outcome{Name: brain.LowScore, State: OutcomeBuiltIn}}}
	got := GoalOutcomes(goals)
	if len(got) != 1 || got[0].Custom.Key != "order_id" {
		t.Fatalf("outcomes = %+v", got)
	}
	f := olist()
	p := brain.PlanOutcomes(f).WithGoals(got)
	if len(p.Outcomes) != 4 || p.Outcomes[3].Rule != brain.GoalRule {
		t.Fatalf("plan outcomes = %+v", p.Outcomes)
	}
}

func TestSlug(t *testing.T) {
	if got := Slug("More reviews on products with NONE!"); got != "more-reviews-on-products-with-none" {
		t.Fatal(got)
	}
	if got := Slug(strings.Repeat("abc ", 30)); len(got) > 41 {
		t.Fatal(got)
	}
}

func TestCandidatesJoinTheDataGoalsAndAreStored(t *testing.T) {
	f := olist()
	p := brain.PlanOutcomes(f)
	ok := Candidate{Name: "Any review", Label: "the order gets any review", Table: "olist_order_reviews", Condition: `"review_score" IS NOT NULL`, Act: ActReview, Origin: "pack:shop"}
	bad := Candidate{Name: "Late", Label: "late", Table: "olist_orders_full", Condition: `"order_delivered_customer_date" > "order_estimated_delivery_date"`}
	ps := paysim()
	row := CandidateGoal(ps, brain.PlanOutcomes(ps), Candidate{Name: "fraud", Label: "fraud", Table: "paysim", Condition: `"is_fraud" = 1`})
	if row.Outcome.State != OutcomeCannotLearn {
		t.Fatalf("row candidate = %+v", row)
	}
	goals := DataGoals(f, p, olistFacts(), olistActions(), ok, bad)
	var got, leak Goal
	for _, g := range goals {
		switch g.ID {
		case "any-review":
			got = g
		case "late":
			leak = g
		}
	}
	if got.Outcome.State != OutcomeLearnable || got.Outcome.Spec == nil || got.Origin != "pack:shop" || got.Source != SourceData {
		t.Fatalf("candidate goal = %+v", got)
	}
	if leak.ID != "" && leak.Outcome.State != OutcomeFailed {
		t.Fatalf("leaking candidate = %+v", leak)
	}
	b := &fakeBlobs{}
	if err := WriteGoals(context.Background(), b, f.ID, ModeDataOnly, goals, now); err != nil {
		t.Fatal(err)
	}
	r, err := ReadGoals(context.Background(), b, f.ID)
	if err != nil || len(r.Goals) != len(goals) || r.Goals[0].Outcome == "" || r.Goals[0].Source == "" {
		t.Fatalf("goals %+v err %v", r, err)
	}
	if r, _ := ReadGoals(context.Background(), &fakeBlobs{}, "x"); len(r.Goals) != 0 {
		t.Fatal("no goals stored yet")
	}
}

func TestValidateClaimsRepairsWhatWeakModelsGetWrong(t *testing.T) {
	f := olist()
	text := "customer_id is one person. Any review within 30 days counts."
	in := []Claim{
		{Kind: "definition with template identity", Sentence: "customer_id is one person.", Template: TemplateIdentity, Table: "olist_orders_full", Column: "customer_id", Against: "customer_id"},
		{Kind: KindGoal, Sentence: "Any review within 30 days counts.", Table: "olist_order_reviews", Condition: `olist_order_reviews.review_score IS NOT NULL`},
	}
	parsed := ParseClaims(`{"claims": [{"kind": "Definition with template identity", "sentence": "x"}]}`)
	if parsed[0].Kind != KindDefinition {
		t.Fatalf("kind = %q", parsed[0].Kind)
	}
	in[0].Kind = firstWord(in[0].Kind)
	got := ValidateClaims(text, f, in)
	if len(got) != 2 || got[0].Table != "olist_customers" || got[0].Against != "customer_unique_id" {
		t.Fatalf("identity = %+v", got)
	}
	if got[1].Condition != "review_score IS NOT NULL" {
		t.Fatalf("condition = %q", got[1].Condition)
	}
	if firstWord("") != "" {
		t.Fatal("empty kind")
	}
}

func TestAGoalKeepsABuiltInOutcomeOnlyWhenItsWordsFit(t *testing.T) {
	cases := map[string]string{
		"catch more fraud":                   "",
		"more reviews on products with none": brain.ReviewText,
		"more repeat customers":              brain.Repurchase,
	}
	for text, want := range cases {
		for _, o := range []string{brain.Repurchase, brain.ReviewText, brain.LowScore} {
			got := shapeGoal(Claim{Text: text, Outcome: o})
			if got.Outcome != "" && got.Outcome != want {
				t.Fatalf("%s: %s became %s", text, o, got.Outcome)
			}
			if o == want && got.Outcome != want {
				t.Fatalf("%s: lost %s", text, want)
			}
		}
	}
	if got := shapeGoal(Claim{Text: "catch more fraud", Outcome: brain.Repurchase}); got.Outcome != "" {
		t.Fatalf("fraud kept %s", got.Outcome)
	}
}

func TestGoalTextAndTableAreTidied(t *testing.T) {
	f := paysim()
	got := ValidateClaims("We want to catch more fraud.", f, []Claim{{Kind: KindGoal, Text: "We want to catch more fraud.", Sentence: "We want to catch more fraud.", Condition: `paysim.is_fraud = 1`}})
	if len(got) != 1 || got[0].Text != "catch more fraud" || got[0].Table != "paysim" || got[0].Condition != "is_fraud = 1" {
		t.Fatalf("goal = %+v", got)
	}
}

func TestAGoalWithoutATableTakesTheOneItsColumnsBelongTo(t *testing.T) {
	f := olist()
	if got := inferTable(f, `"review_score" >= 4`); got != "olist_order_reviews" {
		t.Fatalf("table = %q", got)
	}
	if got := inferTable(f, `"order_id" IS NOT NULL`); got != "" {
		t.Fatalf("a column in several tables must not pick one: %q", got)
	}
	if got := inferTable(f, `"shoe" = 1`); got != "" {
		t.Fatalf("no column: %q", got)
	}
}

func TestAWrongBuiltInOutcomeIsSwappedForTheOneItsWordsFit(t *testing.T) {
	if got := shapeGoal(Claim{Text: "more reviews on products with none", Outcome: brain.LowScore}); got.Outcome != brain.ReviewText {
		t.Fatalf("outcome = %q", got.Outcome)
	}
	if got := shapeGoal(Claim{Text: "fewer bad reviews from repeat buyers", Outcome: brain.ReviewText}); got.Outcome != brain.ReviewText {
		t.Fatalf("fitting outcome kept: %q", got.Outcome)
	}
	if got := shapeGoal(Claim{Text: "catch fraud", Outcome: "nonsense"}); got.Outcome != "" {
		t.Fatalf("unknown outcome = %q", got.Outcome)
	}
}

func TestAGoalWhoseLabelFailsFallsBackToTheBuiltInItsWordsFit(t *testing.T) {
	f := olist()
	c := Claim{Kind: KindGoal, Text: "more reviews on products with none", Table: "olist_order_reviews", Condition: "EXISTS (SELECT 1) = 1"}
	if o := BuildOutcome(context.Background(), &fakeQueries{}, f, brain.PlanOutcomes(f), c); o.Name != brain.ReviewText || o.State != OutcomeBuiltIn {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestPlainGoalKeepsTheHeadOfTheSentence(t *testing.T) {
	if got := plainGoal("We want more good reviews: an order counts when it gets one."); got != "more good reviews" {
		t.Fatal(got)
	}
}

func checkRepeatRisks(t *testing.T, repeat Proposal, id string) {
	t.Helper()
	risks := strings.Join(repeat.Risks, " ")
	for _, want := range []string{"Small sample: 300", "The simple rule decides"} {
		if !strings.Contains(risks, want) {
			t.Fatalf("risks %q lack %q", risks, want)
		}
	}
	if strings.Contains(risks, "customer_id") || !slices.Contains(repeat.Goal.Claims, id) {
		t.Fatalf("a contradicted claim is a tag, not a risk: %v claims %v", repeat.Risks, repeat.Goal.Claims)
	}
	if slices.ContainsFunc(repeat.Saw, func(x Seen) bool { return strings.Contains(x.Text, "customer_id") }) {
		t.Fatalf("saw = %+v", repeat.Saw)
	}
}
