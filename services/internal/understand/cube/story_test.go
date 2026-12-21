package cube

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

type answer struct {
	all  []string
	rows []readout.Row
}

// fakeCube answers each query with the first answer whose every part the SQL holds.
type fakeCube struct {
	answers []answer
	mu      sync.Mutex
	ran     []string
}

func (f *fakeCube) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	f.mu.Lock()
	f.ran = append(f.ran, sql)
	f.mu.Unlock()
	for _, a := range f.answers {
		ok := true
		for _, part := range a.all {
			ok = ok && strings.Contains(sql, part)
		}
		if ok {
			return a.rows, nil
		}
	}
	return nil, fmt.Errorf("no answer for %s", sql)
}

func tripPlan() Plan {
	return Plan{Dataset: "taxi", Version: 2, Rows: 1000, Shape: ShapeTrip, Time: "pickup", End: "dropoff", Place: "zone", Amount: "fare", Distance: "miles",
		Card: "payment_type", CardValue: "1", CashValue: "2", Empty: []string{"flag", "surcharge"}, ByValue: []string{"vendor"}, Positive: []string{"surcharge"},
		Rules: []clean.Rule{{Name: "negative fare", Kind: clean.KindError, Column: "fare", Op: "<", Value: 0}}}
}

func yearMonths(year string, cells ...string) []readout.Row {
	out := make([]readout.Row, 0, 12)
	for m := 1; m <= 12; m++ {
		out = append(out, append(readout.Row{fmt.Sprintf("%s-%02d", year, m)}, cells...))
	}
	return out
}

func tripCube() *fakeCube {
	month := append(yearMonths("2011", "100", "98", "40", "60", "1", "300", "1050", "86400"), yearMonths("2016", "75", "74", "50", "25", "0", "200", "860", "72000")...)
	var hours []readout.Row
	for h := range 24 {
		miles, rides := "10", "10"
		if h == 5 {
			miles = "25"
		}
		if h == 19 {
			rides = "40"
		}
		hours = append(hours, readout.Row{fmt.Sprint(h), "weekday", rides, rides, "0", "0", "0", miles, "0", "3600"})
	}
	var places []readout.Row
	for z := range 20 {
		rides := fmt.Sprint(200_000 - z*1000)
		places = append(places, readout.Row{fmt.Sprint(100 + z), "weekday", "day", rides, rides, "0", "0", "0", fmt.Sprint(8 + z), "0", "3600"},
			readout.Row{fmt.Sprint(100 + z), "weekday", "night", "5", "5", "0", "0", "0", "20", "0", "3600"})
	}
	starts := []readout.Row{{"2014-06", "10", "0", "0", "0"}, {"2014-07", "10", "0", "0", "0"}, {"2014-08", "10", "0", "10", "0"}, {"2014-09", "10", "0", "0", "0"},
		{"2015-01", "10", "0", "0", "8"}, {"2015-02", "10", "0", "0", "9"}}
	byValue := []readout.Row{{"vendor", "1", "2014-06", "1000", "0", "0"}, {"vendor", "2", "2014-06", "1000", "1000", "0"}, {"vendor", "2", "2014-07", "1000", "1000", "0"},
		{"vendor", "2", "2014-08", "1000", "0", "0"}, {"vendor", "2", "2014-09", "1000", "0", "0"}, {"vendor", "2", "2014-10", "1000", "0", "0"}}
	return &fakeCube{answers: []answer{
		{[]string{"UNNEST"}, []readout.Row{{"fare", "9", "50"}, {"fare", "11", "49"}, {"fare", "60", "1"}}},
		{[]string{"__sample"}, []readout.Row{{"-5", "3"}}},
		{[]string{"grain = 'month'", `"r0"`}, []readout.Row{{"2014-03", "40"}, {"2015-01", "2"}}},
		{[]string{"grain = 'month'", `"e_flag"`}, starts},
		{[]string{"grain = 'month'"}, month},
		{[]string{"grain = 'hour_day'"}, hours},
		{[]string{"grain = 'place_band'"}, places},
		{[]string{"grain = 'by_value'"}, byValue},
	}}
}

func tellTaxi(t *testing.T) (Story, *fakeCube) {
	t.Helper()
	q := tripCube()
	st := State{Status: StatusBuilt, Rows: 1000, CleanRows: 990, At: "2026-12-18T12:00:00Z"}
	story, err := Tell(context.Background(), q, tripPlan(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(story.Statements) == 0 || len(story.Statements) > MaxStatements {
		t.Fatalf("statements %+v", story.Statements)
	}
	return story, q
}

func statementsByID(t *testing.T, story Story) map[string]Statement {
	t.Helper()
	byID := map[string]Statement{}
	for i := range story.Statements {
		s := story.Statements[i]
		byID[s.ID] = s
		if s.SQL == "" || s.Denominator == "" || !strings.Contains(s.Cells, "_dataset_version = 2") {
			t.Errorf("%s has no SQL, denominator or cube rows: %+v", s.ID, s)
		}
	}
	return byID
}

func TestATripStoryReadsTheCubeWithRatiosOfSumsAndTheirLabels(t *testing.T) {
	story, _ := tellTaxi(t)
	want := map[string][]string{
		"volume":        {"Rides fell 25.0% from 2011 (1,200) to 2016 (900)", "matched rides, not demand"},
		"fare_per_mile": {"went from 3.50 USD in 2011 to 4.30 USD in 2016", "the sum of fare over the sum of miles", "median fare is"},
		"speed_by_hour": {"10.0 mph at 0:00 against 25.0 mph at 5:00", "taxi trip speed, not road speed"},
		"busy_hours":    {"19:00 is the busiest weekday hour"},
		"places":        {"The top 15 of 20 zone values", "zone 100, moves at 8.0 mph by day"},
	}
	byID := statementsByID(t, story)
	for id, parts := range want {
		for _, part := range parts {
			if !strings.Contains(byID[id].Text, part) {
				t.Errorf("%s: no %q in %q", id, part, byID[id].Text)
			}
		}
	}
	if byID["volume"].Value != -25 {
		t.Errorf("volume %+v", byID["volume"])
	}
	if !strings.Contains(story.CleanDrop, "The clean rules leave out 36 of 2,100 rows") || !strings.Contains(story.CleanDrop, "Of them, 12 hold an impossible value") || len(story.CleanByYear) != 2 {
		t.Errorf("clean drop %q", story.CleanDrop)
	}
	if story.ShapeLine != "One row per trip, with its start time, pickup place and fare." {
		t.Errorf("shape line %q", story.ShapeLine)
	}
}

func TestATripStoryCountsItsRulesWithExamplesAndFindsItsFieldStarts(t *testing.T) {
	story, q := tellTaxi(t)
	if r := story.Rules[0]; r.Count != 42 || r.Months[0] != "2014-03" || r.SQL != `CAST("fare" AS double) < 0` {
		t.Errorf("rule %+v", r)
	}
	starts := map[string]Start{}
	for _, s := range story.Starts {
		starts[s.Column+":"+s.Kind] = s
	}
	if g := starts["surcharge:missing"]; g.Rows != 10 || !strings.Contains(g.Text, "Aug 2014") {
		t.Errorf("gap %+v in %+v", g, story.Starts)
	}
	if c := starts["surcharge:starts"]; c.Month != "2015-01" {
		t.Errorf("charge start %+v", c)
	}
	if v := starts["flag:not_recorded"]; v.Value != "vendor=2" || v.Rows != 2000 || !strings.Contains(v.Text, "Not recorded by vendor 2 before Aug 2014") {
		t.Errorf("value start %+v", v)
	}
	AddExamples(context.Background(), q, tripPlan(), []string{"fare", "payment_type"}, story.Rules)
	if ex := story.Rules[0].Examples; len(ex) != 1 || ex[0]["fare"] != "-5" {
		t.Errorf("examples %+v", ex)
	}
}

func TestAStoryNeverStatesACauseAboutAMetric(t *testing.T) {
	if err := CheckWording("Rides fell because fares rose.", false); err == nil {
		t.Error("a cause passed")
	}
	if err := CheckWording("CEAP cannot answer because there is no rider id.", false); err != nil {
		t.Error(err)
	}
	if err := CheckWording("A higher fee drives rides down.", true); err != nil {
		t.Error("a proven test may name its effect")
	}
	kept := rank([]Statement{{ID: "a", Text: "Rides fell because fares rose.", Size: 9}, {ID: "b", Text: "Rides fell 25.9%.", Size: 1}})
	if len(kept) != 1 || kept[0].ID != "b" {
		t.Errorf("kept %+v", kept)
	}
}

func telcoPlan() Plan {
	return Plan{Dataset: "telco", Version: 1, Rows: 7043, Shape: ShapeSnapshot, Tenure: "tenure", Outcome: "churn", OutcomeValue: "true",
		Measures: []string{"monthly_charges"}, Segments: []string{"contract"}, Empty: []string{"total_charges"}, When: []string{"tenure", "gender"}}
}

func TestATelcoStoryNamesTheStrongestSegmentAndANotSetWhileField(t *testing.T) {
	q := &fakeCube{answers: []answer{
		{[]string{"grain = 'segment'"}, []readout.Row{{"contract", "Month-to-month", "3875", "1655", "0", "0"}, {"contract", "One year", "1473", "166", "0", "0"}, {"contract", "Two year", "1695", "48", "0", "0"}}},
		{[]string{"grain = 'base'"}, []readout.Row{{"0", "11", "0", "100", "0"}, {"1-12", "2175", "1037", "150000", "69000"}, {"49+", "4857", "832", "306017", "70131"}}},
		{[]string{"grain = 'when'"}, []readout.Row{{"gender", "Female", "3488", "6"}, {"gender", "Male", "3555", "5"}, {"tenure", "0", "11", "11"}, {"tenure", "above 0", "7032", "0"}}},
	}}
	story, err := Tell(context.Background(), q, telcoPlan(), State{Status: StatusBuilt, Rows: 7043}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(story.Statements[0].Text, "42.7% for contract Month-to-month (1,655 of 3,875)") || !strings.Contains(story.Statements[0].Text, "goes with") {
		t.Errorf("segment %+v", story.Statements[0])
	}
	risk := story.Statements[len(story.Statements)-1]
	if risk.ID != "money_at_risk" || !strings.Contains(risk.Text, "Customers with churn hold 139,131 of the 456,117 in monthly charges (30.5%)") {
		t.Errorf("money at risk %+v", story.Statements)
	}
	if len(story.Starts) != 1 || story.Starts[0].Text != "Not set while tenure is 0: all 11 empty rows have tenure 0." || story.Starts[0].Rows != 11 {
		t.Errorf("starts %+v", story.Starts)
	}
}

func TestATransactionStoryWithAnHourIndexHasNoCalendar(t *testing.T) {
	p := Plan{Dataset: "pay", Version: 4, Rows: 300, Shape: ShapeTransaction, Time: "step", TimeKind: TimeIndex, Type: "type", Amount: "amount", Outcome: "is_fraud", OutcomeValue: "1", Measures: []string{"amount"}}
	q := &fakeCube{answers: []answer{
		{[]string{"UNNEST"}, []readout.Row{{"amount", "10", "150"}, {"amount", "1000", "150"}}},
		{[]string{"grain = 'day'"}, []readout.Row{{"10", "50", "1", "500", "50"}, {"2", "100", "1", "1000", "100"}, {"", "0", "0", "0", "0"}, {"3", "150", "2", "1500", "150"}}},
		{[]string{"grain = 'type'"}, []readout.Row{{"PAYMENT", "200", "0", "2000", "200"}, {"TRANSFER", "100", "4", "90000", "100"}}},
		{[]string{"grain = 'band'"}, []readout.Row{{"1000.00 to 10000.00", "200", "0", "0", "200"}, {"0", "100", "0", "0", "100"}}},
	}}
	story, err := Tell(context.Background(), q, p, State{Status: StatusBuilt, Rows: 300}, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, s := range story.Statements {
		text += s.Text + "\n"
	}
	for _, want := range []string{"day index (step / 24) go from 100 in day 2 to 50 in day 10", "band is 1,000 to 10,000", "Is fraud is set on 4 of 300 transactions", "type TRANSFER holds 97.8% of the amount"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "month") {
		t.Errorf("an hour index has no month:\n%s", text)
	}
}

func TestALogStorySaysTheDataRepeats(t *testing.T) {
	p := Plan{Dataset: "hdfs", Version: 1, Rows: 900, Shape: ShapeLog, Time: "event_time", Level: "level", Template: "template_id", Partition: LogPartition}
	q := &fakeCube{answers: []answer{
		{[]string{"grain = 'hour_level'"}, []readout.Row{{"INFO", "800"}, {"WARN", "100"}}},
		{[]string{"grain = 'template'"}, []readout.Row{{"E5", "600"}, {"E9", "300"}}},
	}}
	st := State{Status: StatusBuilt, Rows: 900, Repeats: &Repeats{Copies: 9, Days: 10.6}}
	story, err := Tell(context.Background(), q, p, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if story.Repeats != "The data repeats: 9 copies of one 10.6-day window." || story.Statements[0].ID != "repeats" {
		t.Errorf("repeats %q %+v", story.Repeats, story.Statements)
	}
}

type memBlobs map[string][]byte

func (m memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"/"+sk] = body
	return nil
}

func (m memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"/"+sk]
	return b, ok, nil
}

func TestAStateSaysWhetherABuildIsStillRunningAndSizesLikeTheIngest(t *testing.T) {
	b, now := memBlobs{}, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	if _, found, _ := ReadState(context.Background(), b, "taxi", 2); found {
		t.Fatal("no state yet")
	}
	if err := MarkBuilding(context.Background(), b, "taxi", 2, now); err != nil {
		t.Fatal(err)
	}
	st, found, err := ReadState(context.Background(), b, "taxi", 2)
	if err != nil || !found || !st.Running(now.Add(time.Hour)) || st.Running(now.Add(4*time.Hour)) {
		t.Fatalf("state %+v %v %v", st, found, err)
	}
	body, _ := json.Marshal(map[string]any{"status": "failed", "reason": "counts do not match: the cube holds 1 rows, the version 2"})
	b["CUBE#taxi/VERSION#000002"] = body
	st, _, _ = ReadState(context.Background(), b, "taxi", 2)
	if st.Status != StatusFailed || st.Running(now) || !strings.HasPrefix(st.Reason, "counts do not match") {
		t.Fatalf("state %+v", st)
	}
	z := Sizing{MaxWorkers: 20, RowsPerWorkerSecond: 50_000, TargetHours: 0.25}
	if w, m := z.Size(962_681_221); w != 20 || m != 45 {
		t.Errorf("taxi %d workers %d minutes", w, m)
	}
	if w, m := z.Size(7043); w != 2 || m != 30 {
		t.Errorf("telco %d workers %d minutes", w, m)
	}
	if w, m := (Sizing{}).Size(5); w != 2 || m != 30 {
		t.Errorf("no sizing %d %d", w, m)
	}
}

func TestARareRuleOnALargeTableReadsItsExamplesFromOneMonth(t *testing.T) {
	p := tripPlan()
	p.Rows = 962_681_221
	q := &fakeCube{answers: []answer{{[]string{"__sample"}, nil}, {[]string{`FROM "ds_taxi"`, "date_parse('2014-03'"}, []readout.Row{{"-7", "1"}}}}}
	rules := []RuleCount{{Name: "negative fare", SQL: `CAST("fare" AS double) < 0`, Count: 3, Months: []string{"2014-03"}}, {Name: "none", Count: 0}}
	AddExamples(context.Background(), q, p, []string{"fare", "payment_type"}, rules)
	if len(rules[0].Examples) != 1 || rules[0].Examples[0]["fare"] != "-7" || rules[1].Examples != nil {
		t.Fatalf("examples %+v", rules)
	}
	rules = []RuleCount{{Name: "negative fare", SQL: "x", Count: 3}}
	AddExamples(context.Background(), q, p, []string{"fare"}, rules)
	if rules[0].ExamplesNote == "" {
		t.Fatal("a rule with no example says why")
	}
}

func TestAGrowthOverTenTimesReadsAsTimes(t *testing.T) {
	if got := moved(1099.162); got != "grew 1100.2 times" {
		t.Fatalf("moved %q", got)
	}
	if got := moved(0.25); got != "rose 25.0%" {
		t.Fatalf("moved %q", got)
	}
}

func TestTheAverageAmountDividesTheCleanSumByTheCleanCount(t *testing.T) {
	d := Centroids{{M: 30, W: 1}, {M: 40, W: 1}}
	types := Cells{Rows: []Cell{{Key: []string{"Swipe"}, N: map[string]float64{"rows": 100, "s_amount": 4000, "n_amount": 80}}}}
	got := txAmount(Plan{Amount: "amount"}, types, map[string]Centroids{"amount": d}, "", "total")
	if !strings.Contains(got.Text, "the average is 50.") {
		t.Fatalf("amount %q", got.Text)
	}
}

func TestATripStoryNamesItsPlacesOnceTheZoneLookupIsRead(t *testing.T) {
	st := State{Status: StatusBuilt, Rows: 1000, CleanRows: 990, At: "2026-12-18T12:00:00Z"}
	story, err := Tell(context.Background(), tripCube(), tripPlan(), st, PlaceNames{"100": "Penn Station"})
	if err != nil {
		t.Fatal(err)
	}
	places := statementsByID(t, story)["places"]
	for _, part := range []string{"The top 15 of 20 zones hold", "The slowest of them, Penn Station, moves"} {
		if !strings.Contains(places.Text, part) {
			t.Errorf("no %q in %q", part, places.Text)
		}
	}
	if places.Points[0].Label != "Penn Station" || !story.Named {
		t.Errorf("bars %+v named %v", places.Points, story.Named)
	}
}

func TestAShapeLineSaysWhatARowHoldsWithoutColumnNames(t *testing.T) {
	line := ShapeLine(tripPlan(), "taxi ride")
	if line != "One row per taxi ride, with its start time, pickup place and fare." {
		t.Errorf("line %q", line)
	}
	snap := ShapeLine(Plan{Shape: ShapeSnapshot, Outcome: "Churn", Tenure: "tenure"}, "customer")
	if snap != "One row per customer, with whether they left and how long they stayed." {
		t.Errorf("snapshot %q", snap)
	}
}

func TestALogStoryNamesEachTemplateByItsText(t *testing.T) {
	p := Plan{Dataset: "hdfs", Version: 1, Rows: 900, Shape: ShapeLog, Time: "event_time", Level: "level", Template: "template_id", TemplateText: "event_type",
		Partition: LogPartition}
	long := "dfs.DataNode$DataXceiver: Receiving block blk_<NUM> src: /<IP>:<NUM> dest: /<IP>:<NUM>"
	q := &fakeCube{answers: []answer{
		{[]string{"grain = 'hour_level'"}, []readout.Row{{"INFO", "800"}, {"WARN", "100"}}},
		{[]string{"grain = 'template'"}, []readout.Row{{"t1", "600"}, {"t2", "300"}}},
		{[]string{`max("event_type")`, `FROM "ds_hdfs"`, "_dataset_version = 1"}, []readout.Row{{"t1", long}, {"t2", "dfs.FSDataset: Deleting block"}}},
	}}
	story, err := Tell(context.Background(), q, p, State{Status: StatusBuilt, Rows: 900}, nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(story.Statements, func(s Statement) bool { return s.ID == "templates" })
	if i < 0 || !strings.Contains(story.Statements[i].Text, `t1 "dfs.DataNode$DataXceiver: Receiving block blk_<NUM> src: …" 66.7% (600)`) ||
		!strings.Contains(story.Statements[i].Text, `t2 "dfs.FSDataset: Deleting block" 33.3% (300)`) {
		t.Fatalf("templates %+v", story.Statements)
	}
}
