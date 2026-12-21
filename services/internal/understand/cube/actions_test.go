package cube

import (
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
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
	fee := slices.IndexFunc(acts, func(a BusinessAction) bool { return a.Lever == ActSetPrice })
	if fee < 0 {
		t.Fatal("no price test action")
	}
	checkPriceTestAction(t, qs, acts[fee])
}

// checkPriceTestAction holds that the set_price action is a price test letter to the regulator that claims no effect,
// quotes its past evidence with strength labels and keeps the evidence ids of its lever.
func checkPriceTestAction(t *testing.T, qs Questions, a BusinessAction) {
	t.Helper()
	c := a.PriceTest
	if a.Kind != KindPriceTest || a.Effect != program.EffectUntilRead || a.Strength != "" || !strings.HasPrefix(a.Who, "ask the regulator") || c == nil {
		t.Fatalf("price test action %+v", a)
	}
	if c.Mode != program.PriceTestLetter || c.Setter != "the regulator" || c.Effect != program.EffectUntilRead || len(c.Evidence) == 0 ||
		len(c.Hours) == 0 || !strings.HasPrefix(c.Change, "a peak-hour price on weekday rides ") {
		t.Fatalf("card %+v", c)
	}
	ids := append([]string{a.QuestionID}, a.Evidence...)
	for _, e := range c.Evidence {
		if !slices.Contains(ids, e.ID) || program.StrengthWords[e.Strength] == "" || asked(t, qs, e.ID).Answer.Text != e.Text {
			t.Fatalf("evidence %+v not of ids %v", e, ids)
		}
	}
	if !slices.ContainsFunc(c.Evidence, func(e program.Evidence) bool { return e.Strength == StrengthEstimated }) {
		t.Fatalf("the 2012 fare change is not quoted as estimated from a change: %+v", c.Evidence)
	}
}

func TestAPriceTestIsARouteTestWhenTheRoleSetsPrices(t *testing.T) {
	qs := Questions{Role: "regulator", Roles: []Role{{ID: "regulator", Name: "Regulator", Acts: []string{ActSetPrice}}}}
	if c := priceTestCard(qs); c.Mode != program.PriceTestRoute || c.Setter != "you, the regulator" {
		t.Fatalf("card %+v", c)
	}
	qs.Role = "operator"
	if c := priceTestCard(qs); c.Mode != program.PriceTestLetter || c.Setter != "the regulator" {
		t.Fatalf("card %+v", c)
	}
	c := priceTestCard(Questions{})
	c.addEvidence("x", &Answer{Text: "no label"})
	c.addEvidence("y", &Answer{Text: "Rides rose", Strength: StrengthObserved})
	if c.Setter != "the price setter" || len(c.Evidence) != 1 || c.Evidence[0].ID != "y" {
		t.Fatalf("card %+v", c)
	}
	q := &Question{Slots: map[string]string{"hours": "16:00 to 19:59"}}
	c.addHours(q, &Answer{Numbers: map[string]float64{"from_hour": 19, "to_hour": 16}})
	c.addHours(q, &Answer{Numbers: map[string]float64{"from_hour": 16, "to_hour": 19}})
	c.addHours(q, &Answer{Numbers: map[string]float64{"from_hour": 7, "to_hour": 8}})
	if !slices.Equal(c.Hours, []int{16, 17, 18, 19}) || c.Change != "a peak-hour price on weekday rides 16:00 to 19:59" {
		t.Fatalf("hours %+v", c)
	}
}

func TestSuggestsRankByWhoThenStrengthThenReachAndUncheckedPracticesLast(t *testing.T) {
	mine := func(id, strength string) BusinessAction {
		return BusinessAction{ID: id, Who: "you, the operator", Strength: strength}
	}
	theirs := BusinessAction{ID: "letter", Who: "ask the regulator to change the fee",
		PriceTest: &PriceTestCard{Evidence: []program.Evidence{{Strength: StrengthProven}}}}
	got := RankSuggests([]Suggestion{
		{Action: theirs, Reach: 1e6},
		{Action: mine("unchecked", StrengthProven), Reach: 1e9, NotChecked: true},
		{Action: mine("small", StrengthObserved), Reach: 10},
		{Action: mine("big", StrengthObserved), Reach: 1000},
		{Action: mine("estimated", StrengthEstimated)},
	})
	var ids []string
	for i, a := range got {
		ids = append(ids, a.ID)
		if a.Rank != i+1 {
			t.Fatalf("rank %+v", a)
		}
	}
	if strings.Join(ids, ",") != "estimated,big,small" {
		t.Fatalf("order %v", ids)
	}
	got = RankSuggests([]Suggestion{{Action: mine("unchecked", StrengthProven), NotChecked: true}, {Action: theirs}})
	if got[0].ID != "letter" || evidenceStrength(theirs) != 3 {
		t.Fatalf("an unchecked practice ranked above a data-backed action: %+v", got)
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
	qs := Questions{Shape: ShapeTransaction, Role: "risk_lead", Roles: Roles(ShapeTransaction, RolesShape), Goals: []string{"catch the risky transactions"}, Asked: []Asked{model}}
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

func TestSnapshotAndTransactionActionsNameTheirSegment(t *testing.T) {
	g := grammar{p: Plan{Tenure: "tenure", Outcome: "churn", Type: "use_chip", Amount: "amount"}, rows: 7032}
	cell := func(key string, events, rows float64) Cell {
		return Cell{Key: []string{key}, N: map[string]float64{"outcome": events, "rows": rows, "s_amount": rows}}
	}
	tenure, ok := g.snapshotTenure(Cells{Rows: []Cell{cell("13-24", 294, 1024), cell("1-12", 1037, 2175)}})
	if !ok || tenure.a.Where != "the customers at tenure 1-12, 47.68% (1,037 of 2,175), the highest churn rate" {
		t.Fatalf("tenure where %q", tenure.a.Where)
	}
	keep := Asked{Question: tenure.q, Answer: tenure.a}
	keep.Question.Lever, keep.Question.Actionability = ActKeep, 1
	acts := BusinessActions(Questions{Shape: ShapeSnapshot, Roles: Roles(ShapeSnapshot, RolesShape), Asked: []Asked{keep}}, AskCheck{Mode: AskRoute})
	if len(acts) != 1 || acts[0].Where != tenure.a.Where {
		t.Fatalf("keep action %+v", acts)
	}
	money, ok := g.moneyByType(Cells{Rows: []Cell{cell("Swipe Transaction", 1, 15_000), cell("Online Transaction", 1, 3000)}})
	if !ok || money.a.Where != "use chip Swipe Transaction, 83.3% of amount" {
		t.Fatalf("money where %q", money.a.Where)
	}
}

func TestALabelModelReadsByItsOutcome(t *testing.T) {
	g := grammar{p: Plan{Shape: ShapeTransaction}, rows: 306_921}
	f, ok := g.model(&Model{Name: "label-paysim_full-is_fraud", Predicts: "the transaction is fraud", Entity: "transaction", AUC: 0.99, TestRows: 1000})
	if !ok || strings.Contains(f.q.Text+f.a.Text, "label-") || !strings.Contains(f.a.Text, "The fraud model ranks transactions") {
		t.Fatalf("question %q answer %q", f.q.Text, f.a.Text)
	}
	f.q.Lever, f.q.Actionability = ActReview, 1
	qs := Questions{Shape: ShapeTransaction, Roles: Roles(ShapeTransaction, RolesShape), Asked: []Asked{{Question: f.q, Answer: f.a}}}
	acts := BusinessActions(qs, AskCheck{Mode: AskRoute})
	if len(acts) != 1 || acts[0].Title != "Review the transactions the fraud model ranks highest, within the daily alert budget" {
		t.Fatalf("actions %+v", acts)
	}
	if m := ModelActions(qs, acts, AskCheck{Mode: AskRoute})["label-paysim_full-is_fraud"]; m.Model != "fraud" || m.FeedsID != acts[0].ID {
		t.Fatalf("model action %+v", m)
	}
}

func TestAReviewActionNamesItsTimeUnitAndAnUnwordedLeverMakesNoAction(t *testing.T) {
	review := Asked{Question: Question{ID: "rate_time", Lever: ActReview, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate,
		Slots: map[string]string{"dimension": "month", "outcome": "fraud"}}, Answer: Answer{Text: "x", Where: "month 1997-02"}}
	odd := Asked{Question: Question{ID: "odd", Lever: ActPlace, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate}}
	if acts := BusinessActions(Questions{Shape: ShapeTransaction, Roles: Roles(ShapeTransaction, RolesShape), Asked: []Asked{review, odd}}, AskCheck{Mode: AskRoute}); len(acts) != 0 {
		t.Fatalf("staffing one past month is no action: %+v", acts)
	}
	review.Question.Slots["dimension"], review.Answer.Where = "hour", "weekday 13:00"
	acts := BusinessActions(Questions{Shape: ShapeTransaction, Roles: Roles(ShapeTransaction, RolesShape), Asked: []Asked{review, odd}}, AskCheck{Mode: AskRoute})
	if len(acts) != 1 || acts[0].Title != "Staff reviews for the hours with the highest fraud rate" || acts[0].Where != "weekday 13:00" {
		t.Fatalf("actions %+v", acts)
	}
}

func TestAFixActionNamesTheLevelAndWhereItGathers(t *testing.T) {
	fix := Asked{Question: Question{ID: "level_template", Lever: ActFix, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate,
		Slots: map[string]string{"dimension": "template id", "level": "WARN"}}, Answer: Answer{Text: "x", Where: "WARN lines at template id t15"}}
	acts := BusinessActions(Questions{Shape: ShapeLog, Roles: Roles(ShapeLog, RolesShape), Asked: []Asked{fix}}, AskCheck{})
	if len(acts) != 1 || acts[0].Title != "Open a fix for the WARN lines that gather at one template id" {
		t.Fatalf("actions %+v", acts)
	}
}

func TestACashPlanServesTheFinanceGoalAndAWatchNeedsNoHoldout(t *testing.T) {
	plan := Asked{Question: Question{ID: "amount_band", Lever: ActForecast, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate,
		Goal: "catch the risky transactions", Slots: map[string]string{"dimension": "amount band"}}, Answer: Answer{Text: "x"}}
	acts := BusinessActions(Questions{Shape: ShapeTransaction, Roles: Roles(ShapeTransaction, RolesShape), Asked: []Asked{plan}}, AskCheck{Mode: AskRoute})
	if len(acts) != 1 || acts[0].Goal != "know where the money moves" {
		t.Fatalf("actions %+v", acts)
	}
	off := Questions{Shape: ShapeTransaction, Roles: Roles(ShapeTransaction, RolesShape), Goals: []string{"More reviews on products with none"}, Asked: []Asked{plan}}
	if acts := BusinessActions(off, AskCheck{Mode: AskRoute}); len(acts) != 0 {
		t.Fatalf("a cash plan does not serve a reviews goal: %+v", acts)
	}
	off.Goals = []string{"plan the cash the shop needs"}
	if acts := BusinessActions(off, AskCheck{Mode: AskRoute}); len(acts) != 1 {
		t.Fatalf("a cash plan serves a money goal: %+v", acts)
	}
	watch := Asked{Question: Question{ID: "level_share", Lever: ActWatch, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate}, Answer: Answer{Text: "x"}}
	acts = BusinessActions(Questions{Shape: ShapeLog, Roles: Roles(ShapeLog, RolesShape), Asked: []Asked{watch}}, AskCheck{})
	if len(acts) != 1 || strings.Contains(acts[0].Next, "holdout") {
		t.Fatalf("actions %+v", acts)
	}
}

func TestBusyHereNowNamesTheZonesWithTheMostRidesNotTheSlowest(t *testing.T) {
	qs := askEnriched(t, loaded(SourceWeather), nil)
	where := map[string]string{}
	for i := range qs.Asked {
		where[qs.Asked[i].Question.ID] = qs.Asked[i].Answer.Where
	}
	acts := BusinessActions(qs, CheckAsk(business.Table{}, ShapeTrip))
	i := slices.IndexFunc(acts, func(a BusinessAction) bool { return a.Lever == ActMove })
	if i < 0 || where["guidance_test"] == "" || acts[i].Where != where["guidance_test"] {
		t.Fatalf("busy where %q, guidance %q, slowest %q", acts[i].Where, where["guidance_test"], where["place_speed"])
	}
	if busiest := strings.SplitN(where["place_rides"], ",", 2)[0]; busiest == "" || !strings.HasPrefix(acts[i].Where, busiest) {
		t.Fatalf("busy where %q does not lead with the busiest place of %q", acts[i].Where, where["place_rides"])
	}
	if p := slices.IndexFunc(acts, func(a BusinessAction) bool { return a.Lever == ActPlace }); p >= 0 &&
		(acts[p].Where != where["guidance_test"] || acts[p].Who != "ask your fleet owner to share it with drivers") {
		t.Fatalf("where-to-wait %q, who %q", acts[p].Where, acts[p].Who)
	}
}

func TestBusyHereNowSkipsThePlacesOfAnotherMetricOnItsLever(t *testing.T) {
	slow := Asked{Question: Question{ID: "place_speed", Lever: ActMove, Actionability: 1, Readiness: ReadyNow, Method: MethodAggregate},
		Answer: Answer{Text: "slowest", Where: "zones Penn Station, Union Sq, 10.4% of weekday rides"}}
	busy := Asked{Question: Question{ID: "guidance_test", Lever: ActMove, Actionability: 1, Readiness: NeedsEnrichment, Method: MethodTest},
		Answer: Answer{Text: "no guidance", Where: "zones Upper East Side South, Midtown Center, 12.0% of weekday rides"}}
	acts := BusinessActions(Questions{Shape: ShapeTrip, Roles: Roles(ShapeTrip, RolesShop), Asked: []Asked{slow, busy}}, AskCheck{})
	if len(acts) != 1 || acts[0].Where != busy.Answer.Where {
		t.Fatalf("actions %+v", acts)
	}
}
