package askceap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTrapAMeanOnTheByValueGrainIsRefusedAndReplannedOnTheBaseTable(t *testing.T) {
	byValue := Plan{Table: "ds_nyc_yellow__cube", Grain: GrainByValue, Measures: []Measure{{Name: "mean_tip", Measure: "mean:tip_amount"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "band", Op: "=", Value: "1"}, {Column: "month", Op: "between", Value: []any{"2014-01", "2014-12"}}}, Limit: 1}
	if _, err := Check(taxiScope(), byValue); err == nil || !strings.Contains(err.Error(), "keeps only row counts") {
		t.Fatalf("a mean on by_value passed: %v", err)
	}
	base := Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "mean_tip", Measure: "avg", Column: "fare_amount"}},
		Filters: []Filter{{Column: "payment_type", Op: "=", Value: 1.0}, {Column: "pickup_datetime", Op: "=", Value: "2014"}}, Limit: 1}
	r := newRig(planReply(byValue), planReply(base), "The mean tip was {mean_tip}.")
	r.runner.answers = func(sql string) [][]string {
		if strings.Contains(sql, "AS left_out") {
			return [][]string{{"118415"}}
		}
		return [][]string{{"2.593094", "96047173"}}
	}
	ans, err := r.asker.Ask(context.Background(), call("What was the average tip on rides paid by card in 2014?"))
	if err == nil && ans.State == StateRunning {
		ans, _, err = r.asker.Resume(context.Background(), call(""), ans.AskID)
	}
	if err != nil || ans.State != StateAnswered || ans.Text != "The mean fare amount where payment type is 1 (card), in 2014, was 2.59 dollars after the clean rules (118,415 rides left out)." {
		t.Fatalf("%+v %v", ans, err)
	}
}

func TestTrapAMeasureTheQueryReturnsNoValueForIsDeclinedNeverAPlaceholder(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "mean_tip", Measure: "mean:tip_amount"}}, Limit: 1}
	r := newRig(planReply(p), "{mean_tip}.")
	r.runner.answers = func(string) [][]string { return [][]string{{"", "96047173"}} }
	ans, err := r.asker.Ask(context.Background(), call("What is the average tip?"))
	if err != nil || ans.State != StateCannot || strings.Contains(ans.Text, "{") || !strings.Contains(ans.Text, "no value for the mean tip amount") {
		t.Fatalf("%+v %v", ans, err)
	}
	if err := CheckWords("The mean tip amount: {mean_tip}.", "the mean tip amount", Phrases{}, nil, nil, taxiScope()); !errors.Is(err, ErrUngrounded) {
		t.Fatalf("a placeholder passed the words check: %v", err)
	}
}

func hdfsCall(text string) *Call {
	s := &Scope{Family: "hdfs_1b", Unit: "ops", RuleHash: "r1", Tables: []Table{{Name: "ds_hdfs_1b__cube", Dataset: "hdfs_1b", Version: 1, Cube: true, Shape: "log",
		Noun: "row", Copies: 9, Columns: []Column{{Name: "kind", Words: "level", Type: "string", Values: []string{"INFO", "WARN"}}}}}}
	return &Call{Scope: s, Allowed: []string{"hdfs_1b"}, Analyse: true, Request: Request{Text: text}}
}

func TestTrapACountOnDataThatRepeatsOneWindowSaysWhatOneCopyHolds(t *testing.T) {
	p := Plan{Table: "ds_hdfs_1b__cube", Grain: "hour_level", Measures: []Measure{{Name: "warn_lines", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "WARN"}}, Limit: 1}
	r := newRig(planReply(p), "There were {warn_lines}.")
	r.runner.answers = func(string) [][]string { return [][]string{{"32651370", "32651370"}} }
	ans, err := r.asker.Ask(context.Background(), hdfsCall("How many WARN lines are in the logs?"))
	want := "There were 32,651,370 warn lines. The data holds 9 copies of one window; one copy holds 3,627,930 warn lines."
	if err != nil || ans.Text != want || ans.Numbers[PerCopyPrefix+"warn_lines"] != 3627930 {
		t.Fatalf("%q %+v %v", ans.Text, ans.Numbers, err)
	}
	if ans.ReadAs != "the count of rows, where level is WARN" {
		t.Fatalf("read as %q", ans.ReadAs)
	}
}

func TestTheByValueGrainReadsItsKeysAsColumnAndValue(t *testing.T) {
	c, err := Check(taxiScope(), Plan{Table: "ds_nyc_yellow__cube", Grain: GrainByValue, Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "band", Op: "=", Value: "1"}}, Limit: 1})
	if err != nil || ReadAs(&c) != "the count of rows in rides data, where value is 1 (card) and column is payment_type" {
		t.Fatalf("%q %v", ReadAs(&c), err)
	}
}

func finCall(text string) *Call {
	s := &Scope{Family: "fin_account", Unit: "ops", RuleHash: "r1", Tables: []Table{{Name: "ds_fin_trans__cube", Dataset: "fin_trans", Version: 2, Cube: true, Shape: "transaction",
		Noun: "transaction", Measures: []string{"amount"}, Columns: []Column{{Name: "kind", Words: "type", Type: "string", Values: []string{"PRIJEM", "VYDAJ", "VYBER"}},
			{Name: "month", Type: "string"}}}}}
	return &Call{Scope: s, Allowed: []string{"fin_trans"}, Analyse: true, Request: Request{Text: text}}
}

func TestTrapCzechBankCodesMatchTheirEnglishWords(t *testing.T) {
	p := Plan{Table: "ds_fin_trans__cube", Grain: "base", Measures: []Measure{{Name: "withdrawals", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "VYBER"}, {Column: "year", Op: "=", Value: "1997"}}, Limit: 1}
	r := newRig(planReply(p), "There were {withdrawals} in {year_1997}.")
	r.runner.answers = func(string) [][]string { return [][]string{{"4494", "4494"}} }
	ans, err := r.asker.Ask(context.Background(), finCall("How many withdrawals in 1997?"))
	if err != nil || ans.State != StateAnswered || !strings.Contains(ans.ReadAs, "type is VYBER and") || strings.Contains(strings.ToLower(ans.Text), "withdrawal") {
		t.Fatalf("%+v %v", ans, err)
	}
	if codeNamed("how many card payments", "VYBER") || !codeNamed("money out in 1996", "VYDAJ") || codeNamed("transactions in 1996", "PRIJEM") {
		t.Fatal("code words matched the wrong words")
	}
	if !strings.Contains(PlanPrompt("q", finCall("").Scope, nil, nil, ""), `"VYBER":"cash withdrawal, withdrawal; a question that says these words, not VYBER itself, means VYBER on the operation column:`) {
		t.Fatal("the plan prompt holds no code words")
	}
}

func TestTrapACubeMeanSaysItsUnitAndTheRowsTheCleanRulesLeaveOut(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "mean_fare", Measure: "mean:fare_amount"}},
		Filters: []Filter{{Column: "month", Op: "=", Value: "2012-02"}}, Limit: 1}
	r := newRig(planReply(p), "The average fare was {mean_fare}.")
	r.runner.answers = func(sql string) [][]string {
		if strings.Contains(sql, "AS left_out") {
			return [][]string{{"118415"}}
		}
		return [][]string{{"9.86455", "13361345"}}
	}
	ans, err := r.asker.Ask(context.Background(), call("What was the average fare in February 2012?"))
	want := "The mean fare amount in February 2012 was 9.86 dollars after the clean rules (118,415 rides left out)."
	if err != nil || ans.Text != want {
		t.Fatalf("%q %v", ans.Text, err)
	}
}

func TestTheWordsAreNeverOfferedTheCountsAShareAlreadyHolds(t *testing.T) {
	prompt := PhrasePrompt("the share", Phrases{"churn": "2.8% (48 of 1,695 customers)", "hits_churn": "48", "base_churn": "1,695 customers", "left_out": "9 rides left out"})
	if strings.Contains(prompt, "hits_churn") || strings.Contains(prompt, "base_churn") || strings.Contains(prompt, "left_out") || !strings.Contains(prompt, "{churn}") {
		t.Fatalf("prompt %q", prompt)
	}
}

func TestCodesOwnTextForOneCountSaysThereWere(t *testing.T) {
	c, err := Check(taxiScope(), yearPlan())
	if err != nil {
		t.Fatal(err)
	}
	c.Plan.Measures[0].Name = "rows"
	r := &Result{Groups: []Group{{Values: map[string]float64{"rows": 13342951}, Rows: 13342951}}}
	if got := FillCode(DefaultText(&c, r), BuildPhrases(&c, BuildNumbers(&c, r))); got != "There were 13,342,951 rides in 2016." {
		t.Fatalf("%q", got)
	}
}

func TestTrapAByValuePlanWhoseKindNamesAValueIsRefused(t *testing.T) {
	s := finCall("").Scope
	s.Tables[0].ByValue = []string{"k_symbol", "operation"}
	_, err := Check(s, Plan{Table: "ds_fin_trans__cube", Grain: GrainByValue, Measures: []Measure{{Name: "withdrawals", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "VYBER"}}, Limit: 1})
	if err == nil || !strings.Contains(err.Error(), "VYBER is a value") {
		t.Fatalf("%v", err)
	}
}

func TestAPaymentTypeCodeReadsInWordsAndIsNeverAPhrase(t *testing.T) {
	c, err := Check(taxiScope(), Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "mean_fare", Measure: "avg", Column: "fare_amount"}},
		Filters: []Filter{{Column: "payment_type", Op: "=", Value: 1.0}}, Limit: 1})
	if err != nil || !strings.Contains(ReadAs(&c), "payment type is 1 (card)") {
		t.Fatalf("%q %v", ReadAs(&c), err)
	}
	n := BuildNumbers(&c, &Result{Groups: []Group{{Values: map[string]float64{"mean_fare": 12.5}, Rows: 100}}})
	if _, ok := n["payment_type_1"]; ok {
		t.Fatalf("a payment code became a number: %v", n)
	}
}

func TestTrapAYearOnABaseTableReadsTheStartTimeNotTheDropoff(t *testing.T) {
	s := taxiScope()
	s.Tables[1].Columns = append(s.Tables[1].Columns, Column{Name: "dropoff_datetime", Type: "timestamp", Time: true})
	c, err := Check(s, Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "rides", Measure: "count"}},
		Filters: []Filter{{Column: "dropoff_datetime", Op: "=", Value: "2014"}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckStartTime("How many rides in 2014?", &c); err == nil || !strings.Contains(err.Error(), "use the start time pickup_datetime") {
		t.Fatalf("%v", err)
	}
	if err := CheckStartTime("How many rides dropped off in 2014?", &c); err != nil {
		t.Fatal(err)
	}
}

func TestTrapABaseTableMeanSaysTheRowsItsCleanRulesLeaveOut(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "mean_fare", Measure: "avg", Column: "fare_amount"}},
		Filters: []Filter{{Column: "payment_type", Op: "=", Value: 1.0}}, Limit: 1}
	c, err := Check(taxiScope(), p)
	if err != nil {
		t.Fatal(err)
	}
	kept := Render(&c).Kept
	if !strings.Contains(kept, `count_if(c."fare_amount" >= 0)`) || strings.Contains(kept, `AND (c."fare_amount" >= 0)`) {
		t.Fatalf("%s", kept)
	}
	n := BuildNumbers(&c, &Result{Groups: []Group{{Values: map[string]float64{"mean_fare": 12.5}, Rows: 100}}, LeftOut: 7})
	if got := BuildPhrases(&c, n)["mean_fare"]; got != "12.50 dollars after the clean rules (7 rides left out)" {
		t.Fatalf("%q", got)
	}
}

func TestTrapAByValuePlanThatDropsTheNamedCodeIsRefused(t *testing.T) {
	s := finCall("").Scope
	s.Tables[0].ByValue = []string{"type", "operation"}
	s.Tables[0].Columns[0].Values = append(s.Tables[0].Columns[0].Values, "type", "operation")
	c, err := Check(s, Plan{Table: "ds_fin_trans__cube", Grain: GrainByValue, Measures: []Measure{{Name: "transactions", Measure: "rows"}},
		Groups: []string{"month"}, Filters: []Filter{{Column: "kind", Op: "=", Value: "type"}, {Column: "month", Op: "between", Value: []any{"1997-01", "1997-12"}}}, Limit: 12})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckNamedValues("Transactions of type VYDAJ during 1997", s, &c); err == nil || !strings.Contains(err.Error(), "VYDAJ") {
		t.Fatalf("%v", err)
	}
	c.Plan.Filters = append(c.Plan.Filters, Filter{Column: "band", Op: "=", Value: "VYDAJ"})
	if err := CheckNamedValues("Transactions of type VYDAJ during 1997", s, &c); err != nil {
		t.Fatal(err)
	}
}

func TestTrapAStoredAnswerOnDataThatRepeatsSaysEachCountIsNineCopies(t *testing.T) {
	c := hdfsCall("Count every line of the logs")
	c.Questions = []StoredQuestion{{ID: "q1", Text: "How many log lines are there at each level?", Text46: "INFO 973,155,240; WARN 32,651,370."}}
	r := newRig(`{"kind":"question","questionId":"q1"}`)
	ans, err := r.asker.Ask(context.Background(), c)
	if err != nil || !strings.HasSuffix(ans.Text, "WARN 32,651,370. The data holds 9 copies of one window, so each count is 9 times one copy.") {
		t.Fatalf("%q %v", ans.Text, err)
	}
}

func TestTrapAQuestionAboutCardRidesMustFilterThePaymentType(t *testing.T) {
	all := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "mean_tip", Measure: "mean:tip_amount"}},
		Filters: []Filter{{Column: "month", Op: "between", Value: []any{"2014-01", "2014-12"}}}, Limit: 1}
	c, err := Check(taxiScope(), all)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckPaymentAsked("Average tip on card-paid rides in 2014", taxiScope(), &c); err == nil {
		t.Fatal("a plan over every payment passed")
	}
	if err := CheckPaymentAsked("Average tip in 2014", taxiScope(), &c); err != nil {
		t.Fatal(err)
	}
}

func TestTrapAChangeNamesItsTwoGroupsSoTheWordsCannotTurnItRound(t *testing.T) {
	p := Plan{Table: "ds_hdfs_1b__cube", Grain: "hour_level", Measures: []Measure{{Name: "count", Measure: "rows"}}, Groups: []string{"kind"},
		Order: []Order{{Column: "count", Desc: true}}, Limit: 10}
	r := newRig(planReply(p), "The info level had {diff_count} compared to the warn level.")
	r.runner.answers = func(sql string) [][]string {
		switch {
		case strings.Contains(sql, "AS hidden"):
			return [][]string{{"0"}}
		case strings.HasPrefix(sql, "SELECT c.kind"):
			return [][]string{{"INFO", "973155240", "973155240"}, {"WARN", "32651370", "32651370"}}
		}
		return [][]string{{"1005806610", "1005806610"}}
	}
	ans, err := r.asker.Ask(context.Background(), hdfsCall("Rank the log levels by count"))
	if err != nil || !strings.Contains(ans.Text, "940,503,870 fewer rows (-96.6%) in WARN than in INFO") {
		t.Fatalf("%q %v", ans.Text, err)
	}
}

func TestTheWordsNeverSayOfTheTotalTwice(t *testing.T) {
	p := Plan{Table: "ds_hdfs_1b__cube", Grain: "hour_level", Measures: []Measure{{Name: "count", Measure: "rows"}}, Groups: []string{"kind"}, Limit: 10}
	r := newRig(planReply(p), "{share_count_info} of the total were at INFO level.")
	r.runner.answers = func(sql string) [][]string {
		switch {
		case strings.Contains(sql, "AS hidden"):
			return [][]string{{"0"}}
		case strings.HasPrefix(sql, "SELECT c.kind"):
			return [][]string{{"INFO", "973155240", "973155240"}, {"WARN", "32651370", "32651370"}}
		}
		return [][]string{{"1005806610", "1005806610"}}
	}
	ans, _ := r.asker.Ask(context.Background(), hdfsCall("Rank the log levels by count"))
	if !strings.HasPrefix(ans.Text, "96.8% (973,155,240 of 1,005,806,610 rows) were at INFO level.") {
		t.Fatalf("%q", ans.Text)
	}
}
