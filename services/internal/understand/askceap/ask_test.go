package askceap

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestAFreeAskRunsACheckedPlanAndCodeWritesEveryNumber(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "Manhattan had {diff_rides} in {year_2016} than in {year_2015}.")
	ans, err := r.asker.Ask(context.Background(), call("How many rides did Manhattan lose from 2015 to 2016?"))
	if err != nil {
		t.Fatal(err)
	}
	if ans.State != StateAnswered || ans.Strength != StrengthObserved {
		t.Fatalf("answer %+v", ans)
	}
	if ans.Text != "Manhattan had 8,412,300 fewer rides (-6.1%) in 2016 than in 2015." {
		t.Fatalf("text %q", ans.Text)
	}
	if ans.ReadAs != "the count of rows in rides data, where year is 2015 or 2016 and pickup borough is Manhattan, by year" {
		t.Fatalf("read as %q", ans.ReadAs)
	}
	if ans.Numbers["diff_rides"] != -8412300 || ans.Numbers["total_rides"] != 267387700 || ans.Numbers["year_2015"] != 2015 {
		t.Fatalf("numbers %v", ans.Numbers)
	}
	if !strings.Contains(ans.SQL, "z.\"borough\" = 'Manhattan'") || r.budget.reserved[KindAthena] != CubeReserveUSD || r.budget.settled["res1"] <= 0 {
		t.Fatalf("sql %s budget %+v", ans.SQL, r.budget)
	}
	if len(r.kb.written) != 1 || strings.Contains(r.kb.written[0].Text, "lose") {
		t.Fatalf("the answer entry must hold the read-as line, never the asker's text: %+v", r.kb.written)
	}
}

func TestTheSameKeyReusesAndAReadOnlyCallerCannotAskAnew(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "{diff_rides}.", planReply(boroughPlan()))
	first, _ := r.asker.Ask(context.Background(), call("rides Manhattan 2015 vs 2016"))
	again, err := r.asker.Ask(context.Background(), call("Manhattan rides, 2016 against 2015"))
	if err != nil || again.ReusedFrom == nil || again.ReusedFrom.AskID != first.AskID || len(r.runner.started) != 3 {
		t.Fatalf("no reuse: %+v %v started %d", again, err, len(r.runner.started))
	}
	c := call("rides in Brooklyn")
	c.Analyse = false
	p := boroughPlan()
	p.Filters[0].Value = "Brooklyn"
	r.model.replies = append(r.model.replies, planReply(p))
	ans, _ := r.asker.Ask(context.Background(), c)
	if ans.State != StateNeedsAnalyse || ans.Text != NeedsAnalyse {
		t.Fatalf("a read-only caller ran new SQL: %+v", ans)
	}
}

func TestAReuseAfterAJoinedDatasetLeftReachIsRefused(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "{diff_rides}.", planReply(boroughPlan()))
	_, _ = r.asker.Ask(context.Background(), call("rides Manhattan"))
	c := call("rides Manhattan")
	c.Allowed = []string{"nyc_yellow"}
	ans, err := r.asker.Ask(context.Background(), c)
	if err != nil || ans.State != StateCannot || ans.Text != NoData || len(ans.Numbers) != 0 {
		t.Fatalf("a caller without the joined dataset got %+v %v", ans, err)
	}
}

func TestADigitInTheModelsWordsFallsBackToCodesText(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "Manhattan lost 8412300 rides.")
	ans, _ := r.asker.Ask(context.Background(), call("Manhattan rides lost from 2015 to 2016"))
	if strings.Contains(ans.Text, "8412300") || !strings.Contains(ans.Text, "137,900,000 rides") {
		t.Fatalf("text %q", ans.Text)
	}
}

func TestARefusedPlanGetsOneRetryThenCannotAnswer(t *testing.T) {
	bad := boroughPlan()
	bad.Grain = ""
	r := newRig(planReply(bad), planReply(bad))
	ans, err := r.asker.Ask(context.Background(), call("Manhattan rides in 2015 and 2016"))
	if err != nil || ans.State != StateCannot || ans.Text != NoSafeQuery || r.model.calls != 2 {
		t.Fatalf("%+v %v calls %d", ans, err, r.model.calls)
	}
	if !strings.Contains(r.model.prompts[1], "refused") {
		t.Fatal("the retry does not say why the plan was refused")
	}
}

func TestAStoredQuestionIDReusesThe46AnswerWithItsLabel(t *testing.T) {
	r := newRig(`{"kind":"question","questionId":"trip.change.rides"}`)
	c := call("Did rides drop after the change?")
	c.Questions = []StoredQuestion{{ID: "trip.change.rides", Text: "Did rides change?", Strength: "estimated from a change", Text46: "Rides fell 4.0%.", SQL: []string{"SELECT 1"}, Test: "a two-week holdout"}}
	ans, _ := r.asker.Ask(context.Background(), c)
	if ans.State != StateAnswered || ans.Strength != "estimated from a change" || ans.QuestionID != "trip.change.rides" || len(r.runner.started) != 0 {
		t.Fatalf("%+v", ans)
	}
}

func TestACauseQuestionGetsObservedAndATestOffer(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "{diff_rides}.")
	ans, _ := r.asker.Ask(context.Background(), call("Does rain cause fewer rides in Manhattan?"))
	if ans.Strength != StrengthObserved || !containsLine(ans.Limits, NotCause) || !strings.HasPrefix(ans.Offer, "To know the effect") {
		t.Fatalf("%+v", ans)
	}
}

func TestReadingsBecomeReadAsLinesAndAPickRunsThatPlan(t *testing.T) {
	night := boroughPlan()
	night.Filters = append(night.Filters, Filter{Column: "extra", Op: "=", Value: "night"})
	body, _ := json.Marshal(Reply{Kind: ReplyReadings, Readings: []Plan{boroughPlan(), night}})
	r := newRig(string(body), "{diff_rides}.")
	ans, _ := r.asker.Ask(context.Background(), call("busy Manhattan"))
	if ans.State != StateClarify || len(ans.Readings) != 2 || !strings.Contains(ans.Readings[1].ReadAs, "day or night is night") {
		t.Fatalf("%+v", ans)
	}
	pick := 1
	c := call("")
	c.Request = Request{Reading: &pick, AskID: ans.AskID}
	got, err := r.asker.Ask(context.Background(), c)
	if err != nil || got.State != StateAnswered || !strings.Contains(got.SQL, "c.extra = 'night'") {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestABaseTablePlanRunsInTheBackgroundAndFinishesOnRead(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "min_fare", Measure: "min", Column: "fare_amount"}}, Limit: 1}
	r := newRig(planReply(p))
	r.runner.answers = func(string) [][]string { return [][]string{{"2.5", "900"}} }
	ans, err := r.asker.Ask(context.Background(), call("lowest fare"))
	if err != nil || ans.State != StateRunning || !r.runner.heavy[0] {
		t.Fatalf("%+v %v", ans, err)
	}
	r.runner.pending = 1
	if again, _, _ := r.asker.Resume(context.Background(), call(""), ans.AskID); again.State != StateRunning {
		t.Fatalf("%+v", again)
	}
	done, ok, err := r.asker.Resume(context.Background(), call(""), ans.AskID)
	if err != nil || !ok || done.State != StateAnswered || done.Numbers["min_fare"] != 2.5 || !strings.Contains(done.SQL, `c."fare_amount" >= 0`) {
		t.Fatalf("%+v %v", done, err)
	}
	c := call("")
	c.Allowed = []string{"other"}
	if _, ok, _ := r.asker.Resume(context.Background(), c, ans.AskID); ok {
		t.Fatal("a caller out of reach read a stored answer")
	}
}

func TestRetrievalFiltersOnTheCallersDatasetsAndDropsEntriesThatReadOthers(t *testing.T) {
	r := newRig(`{"kind":"number"}`, planReply(boroughPlan()), "{diff_rides}.")
	r.kb.entries = []Entry{
		{ID: "a", Text: "fine entry", Meta: Meta{Dataset: "nyc_yellow", Read: []string{"nyc_yellow"}, Version: 2, Kind: KindStory}},
		{ID: "b", Text: "joined other unit", Meta: Meta{Dataset: "nyc_yellow", Read: []string{"nyc_yellow", "fhv_trips"}, Version: 2, Kind: KindAnswer}},
		{ID: "c", Text: "old version", Meta: Meta{Dataset: "nyc_yellow", Read: []string{"nyc_yellow"}, Version: 1, Kind: KindStory}},
	}
	_, _ = r.asker.Ask(context.Background(), call("rides"))
	prompt := r.model.prompts[1]
	if !strings.Contains(prompt, "fine entry") || strings.Contains(prompt, "joined other unit") || strings.Contains(prompt, "old version") {
		t.Fatalf("prompt %s", prompt)
	}
	if strings.Join(r.kb.filters[0], ",") != "nyc_yellow,taxi_zones" {
		t.Fatalf("filter %v", r.kb.filters)
	}
}

func TestTheModelsTextNeverKeepsADigit(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	phrases := Phrases{"a": "12 rides"}
	for range 2000 {
		b := make([]byte, 1+rng.IntN(30))
		for i := range b {
			b[i] = " ab{}_z0123456789"[rng.IntN(17)]
		}
		out, err := Fill(string(b), phrases)
		if err == nil && strings.ContainsAny(strings.ReplaceAll(out, "12 rides", ""), "0123456789") {
			t.Fatalf("a digit of the model's own reached %q from %q", out, b)
		}
	}
}

func TestSmallGroupsNeverReachTheModel(t *testing.T) {
	c, _ := Check(taxiScope(), boroughPlan())
	rng := rand.New(rand.NewPCG(5, 6))
	for range 500 {
		var rows [][]string
		for range 5 {
			n := rng.IntN(40)
			rows = append(rows, []string{"2015", "1", itoa(n)})
		}
		for _, g := range ReadRows(&c, rows) {
			if g.Rows < 20 {
				t.Fatalf("group of %v rows kept", g.Rows)
			}
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
