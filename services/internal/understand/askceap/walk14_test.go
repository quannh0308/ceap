package askceap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// walk14Scope is made-up data no fix was tuned on: parcels with couriers and depots, a reading log whose readings come
// from hidden device ids, a ledger counted in steps of one hour, members with a tenure in months, a cube of order
// lines whose base table counts items in qty, and two meter tables whose one row is the same thing.
func walk14Scope() *Scope {
	return &Scope{
		Family: "walk14", Unit: "ops", CubeAt: "2026-12-23T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_parcels", Dataset: "parcels", Version: 1, Noun: "parcel", Rows: 50000, PeopleFree: true,
				Columns: []Column{{Name: "courier", Type: "string", Distinct: 6, Values: []string{"Ace", "Bolt", "Comet", "Dash", "Echo", "Flash Courier"}},
					{Name: "origin_depot_id", Type: "string", Distinct: 40}, {Name: "dest_depot_id", Type: "string", Distinct: 41},
					{Name: "tracking_code", Type: "string", Distinct: 49990}, {Name: "weight_kg", Type: "double", Distinct: 900}}},
			{Name: "ds_meter_log", Dataset: "meter_log", Version: 1, Noun: "meter reading", Rows: 800000, PeopleFree: true, MainTime: "read_day",
				Series: "quantity", Reading: "amount", Place: "dev", PlaceNoun: "meter",
				Columns: []Column{{Name: "read_day", Type: "bigint", Time: true, DayNumber: true}, {Name: "quantity", Type: "string", Distinct: 2, Values: []string{"GAS", "POWER"}},
					{Name: "amount", Type: "bigint", Distinct: 5000}, {Name: "dev", Type: "string", Distinct: 412, Hidden: true}}},
			{Name: "ds_meter_one", Dataset: "meter_one", Version: 1, Noun: "meter reading", Rows: 730, PeopleFree: true, MainTime: "read_day",
				Series: "quantity", Reading: "amount",
				Columns: []Column{{Name: "read_day", Type: "bigint", Time: true, DayNumber: true}, {Name: "quantity", Type: "string", Distinct: 2, Values: []string{"GAS", "POWER"}},
					{Name: "amount", Type: "bigint", Distinct: 500}}},
			{Name: "ds_ledger", Dataset: "ledger", Version: 1, Noun: "transfer", Rows: 90000, Units: map[string]string{"tick": "hours"},
				Columns: []Column{{Name: "tick", Type: "bigint", Distinct: 300}, {Name: "kind", Type: "string", Distinct: 3, Values: []string{"IN", "OUT", "FEE"}}, {Name: "sum_paid", Type: "double", Distinct: 8000}}},
			{Name: "ds_members", Dataset: "members", Version: 1, Noun: "member", Rows: 4000, Units: map[string]string{"months_held": "months"},
				Columns: []Column{{Name: "months_held", Type: "bigint", Distinct: 90}, {Name: "tier", Type: "string", Distinct: 3, Values: []string{"Gold", "Silver", "Bronze"}}}},
			{Name: "ds_sales__cube", Dataset: "sales", Version: 1, Cube: true, Shape: "transaction", Noun: "sale line", Rows: 300000, Measures: []string{"price"},
				Columns: []Column{{Name: "month", Type: "string"}}},
			{Name: "ds_sales", Dataset: "sales", Version: 1, Noun: "sale line", Rows: 300000,
				Columns: []Column{{Name: "sold_at", Type: "timestamp", Time: true}, {Name: "qty", Type: "bigint", Distinct: 300, Means: "how many items the line sold, in the sale"},
					{Name: "price", Type: "double", Distinct: 3000}}},
		},
	}
}

func TestWalk14ACountOfAThingAColumnHoldsCountsItsDistinctValues(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "How many couriers are there?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "couriers", Measure: "count"}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m := c.Plan.Measures[0].Measure; m != "distinct:courier" {
		t.Fatalf("measure %s", m)
	}
	if sql := Render(&c).SQL; !strings.Contains(sql, `COUNT(DISTINCT c."courier")`) {
		t.Fatal(sql)
	}
	if ra := ReadAs(&c); !strings.Contains(ra, "distinct couriers") {
		t.Fatal(ra)
	}
	if !strings.Contains(strings.Join(c.Notes, " "), "one row of this data is one parcel, not one courier") {
		t.Fatalf("%q", c.Notes)
	}
	same, err := checkAgainst(walk14Scope(), "How many couriers are there?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "couriers", Measure: "count", Column: "courier"}}, Limit: 1})
	if err != nil || same.Plan.Measures[0].Measure != "distinct:courier" {
		t.Fatalf("a count of the column itself kept counting rows: %v %+v", err, same.Plan.Measures)
	}
	rows, err := checkAgainst(walk14Scope(), "How many parcels did Ace carry?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "parcels", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "courier", Op: "=", Value: "Ace"}}})
	if err != nil || rows.Plan.Measures[0].Measure != "count" {
		t.Fatalf("a count of the table's own noun changed: %v %+v", err, rows.Plan.Measures)
	}
}

func TestWalk14AColumnWithOneValuePerRowIsWhatARowIs(t *testing.T) {
	c, err := checkAgainst(walk12Scope(), "How many zones are in Brooklyn?", Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "zones", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "borough", Op: "=", Value: "Brooklyn"}}})
	if err != nil || c.Plan.Measures[0].Measure != "count" {
		t.Fatalf("%v %+v", err, c.Plan.Measures)
	}
	b, err := checkAgainst(walk12Scope(), "How many boroughs are there?", Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "boroughs", Measure: "count"}}, Limit: 1})
	if err != nil || b.Plan.Measures[0].Measure != "distinct:borough" {
		t.Fatalf("%v %+v", err, b.Plan.Measures)
	}
}

func TestWalk14ANounTwoColumnsHoldIsPickedByTheQuestionsWordsOrAskedOnce(t *testing.T) {
	sent, err := checkAgainst(walk14Scope(), "How many origin depots sent parcels?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "depots", Measure: "count"}}, Limit: 1})
	if err != nil || sent.Plan.Measures[0].Measure != "distinct:origin_depot_id" {
		t.Fatalf("%v %+v", err, sent.Plan.Measures)
	}
	p := Plan{Table: "ds_parcels", Measures: []Measure{{Name: "depots", Measure: "count"}}, Limit: 1}
	_, err = checkAgainst(walk14Scope(), "How many depots are there?", p)
	var r *Refusal
	if !errors.As(err, &r) || !r.Unit || !strings.Contains(r.Reason, "origin_depot_id, dest_depot_id") {
		t.Fatalf("%v", err)
	}
	c, _ := Check(walk14Scope(), p)
	c.unitSeen = true
	if err := CheckAgainstQuestion("How many depots are there?", walk14Scope(), &c); err != nil || c.Plan.Measures[0].Measure != "distinct:origin_depot_id" ||
		!strings.Contains(strings.Join(c.Notes, " "), "dest_depot_id also hold depots") {
		t.Fatalf("%v %+v %q", err, c.Plan.Measures, c.Notes)
	}
	named, err := checkAgainst(walk14Scope(), "How many depots are there?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "depots", Measure: "count", Column: "dest_depot_id"}}, Limit: 1})
	if err != nil || named.Plan.Measures[0].Measure != "distinct:dest_depot_id" {
		t.Fatalf("the model's own column was not kept: %v %+v", err, named.Plan.Measures)
	}
}

func TestWalk14AHiddenPlaceColumnIsCountedByItsNoun(t *testing.T) {
	s := walk14Scope()
	prompt := PlanPrompt("How many meters sent power readings?", s, nil, nil, "")
	if !strings.Contains(prompt, `"name":"dev","words":"meter"`) || !strings.Contains(prompt, `"countOnly":true`) {
		t.Fatal(prompt)
	}
	c, err := checkAgainst(s, "How many meters sent power readings?", Plan{Table: "ds_meter_log", Measures: []Measure{{Name: "meters", Measure: "count", Column: "dev"}}, Limit: 1,
		Filters: []Filter{{Column: "quantity", Op: "=", Value: "POWER"}}})
	if err != nil || c.Plan.Measures[0].Measure != "distinct:dev" {
		t.Fatalf("%v %+v", err, c.Plan.Measures)
	}
	plain, err := checkAgainst(s, "How many meters sent power readings?", Plan{Table: "ds_meter_log", Measures: []Measure{{Name: "meters", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "quantity", Op: "=", Value: "POWER"}}})
	if err != nil || plain.Plan.Measures[0].Measure != "distinct:dev" {
		t.Fatalf("a modifier of the table's noun read as its own: %v %+v", err, plain.Plan.Measures)
	}
	if ra := ReadAs(&c); !strings.Contains(ra, "distinct meters") {
		t.Fatal(ra)
	}
	if r := falseReason(s, "How many meters sent power readings?", "The table has no meter identifier column listed"); !strings.Contains(r, "that reason is false") {
		t.Fatalf("%q", r)
	}
}

func TestWalk14ACountOfTimesOnATableWithNoTimeCountsItsTimeUnitColumn(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "How many hours does the ledger cover?", Plan{Table: "ds_ledger", Measures: []Measure{{Name: "transfers", Measure: "count"}}, Limit: 1})
	if err != nil || c.Plan.Measures[0].Measure != "distinct:tick" {
		t.Fatalf("%v %+v", err, c.Plan.Measures)
	}
}

func TestWalk14ATimeAmountInAnotherUnitIsTheColumnsUnit(t *testing.T) {
	text := "How many members have stayed longer than 5 years?"
	c, err := checkAgainst(walk14Scope(), text, Plan{Table: "ds_members", Measures: []Measure{{Name: "members", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "months_held", Op: ">", Value: 60.0}}})
	if err != nil || !strings.Contains(strings.Join(c.Notes, " "), "CEAP read 5 years as 60 months of months held") {
		t.Fatalf("%v %q", err, c.Notes)
	}
	_, err = checkAgainst(walk14Scope(), text, Plan{Table: "ds_members", Measures: []Measure{{Name: "members", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "months_held", Op: ">", Value: 5.0}}})
	var r *Refusal
	if !errors.As(err, &r) || !strings.Contains(r.Reason, "5 years is 60 months") {
		t.Fatalf("%v", err)
	}
}

func TestWalk14ACubeRowCountOfAThingItsBaseCountsGoesToTheBase(t *testing.T) {
	_, err := checkAgainst(walk14Scope(), "How many items were sold?", Plan{Table: "ds_sales__cube", Grain: "total", Measures: []Measure{{Name: "sale_lines", Measure: "rows"}}, Limit: 1})
	var r *Refusal
	if !errors.As(err, &r) || !r.Unit || !strings.Contains(r.Reason, "plan on the base table ds_sales") || !strings.Contains(r.Reason, "qty") {
		t.Fatalf("%v", err)
	}
	c, _ := Check(walk14Scope(), Plan{Table: "ds_sales__cube", Grain: "total", Measures: []Measure{{Name: "sale_lines", Measure: "rows"}}, Limit: 1})
	c.unitSeen = true
	if err := CheckAgainstQuestion("How many items were sold?", walk14Scope(), &c); !errors.As(err, &r) || !strings.Contains(r.Reason, "a counter column may count items: qty") || c.unitLine != "" {
		t.Fatalf("a row count got a false no-counter line: %v %q", err, c.unitLine)
	}
	if _, err := checkAgainst(walk14Scope(), "How many sale lines were there?", Plan{Table: "ds_sales__cube", Grain: "total", Measures: []Measure{{Name: "sale_lines", Measure: "rows"}}, Limit: 1}); err != nil {
		t.Fatalf("a count of the cube's own rows was refused: %v", err)
	}
}

func TestWalk14AnAnswerNamesItsTableWhenAnotherTableHoldsTheSameRows(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "How many days in 2023 had gas readings?", Plan{Table: "ds_meter_log", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "quantity", Op: "=", Value: "GAS"}, {Column: "year:read_day", Op: "=", Value: "2023"}}})
	if err != nil {
		t.Fatal(err)
	}
	if ra := ReadAs(&c); !strings.Contains(ra, "meter reading data of meter log") {
		t.Fatal(ra)
	}
	if line := c.scopeLine(); !strings.Contains(line, "This reads meter log; the family also holds meter one") {
		t.Fatal(line)
	}
	if line := (&Checked{Table: &walk14Scope().Tables[0]}).scopeLine(); line != "" {
		t.Fatal(line)
	}
}

func TestWalk14AUnitLineSurvivesTheWaitAndIsRebuiltOnReuse(t *testing.T) {
	old := Answer{Text: "There were 12 rides. This counts rides, not people: one row of this data is one ride, and CEAP found no column that counts people.",
		Limits: []string{"This counts rides, not people: one row of this data is one ride, and CEAP found no column that counts people."}}
	got := reused(old, "a2", false, &Call{}, &Checked{})
	if got.Text != "There were 12 rides." || len(got.Limits) != 0 {
		t.Fatalf("%+v", got)
	}
	now := &Checked{unitLine: "This counts rides, not riders: one row of this data is one ride, and CEAP found no column that counts riders."}
	got = reused(Answer{Text: "There were 12 rides."}, "a3", false, &Call{}, now)
	if !strings.HasSuffix(got.Text, "counts riders.") || len(got.Limits) != 1 {
		t.Fatalf("%+v", got)
	}
	r := newRig("There were {rides}.")
	p := Pending{AskID: "ask9", State: StateRunning, Plan: &Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "rides", Measure: "rows"}}, Limit: 1},
		Queries: QueryIDs{Main: "q1"}, UnitLine: "This counts rides, not people: one row of this data is one ride, and CEAP found no column that counts people."}
	if err := r.asker.Store.SaveAsk(context.Background(), "nyc", &p); err != nil {
		t.Fatal(err)
	}
	c := call("")
	c.Scope.Family = "nyc"
	r.runner.answers = func(string) [][]string { return [][]string{{"150", "150"}} }
	r.runner.started = []string{"SELECT 1"}
	ans, found, err := r.asker.Resume(context.Background(), c, "ask9")
	if err != nil || !found || !strings.Contains(ans.Text, "This counts rides, not people") {
		t.Fatalf("%v %v %+v", err, found, ans)
	}
}

func TestWalk14AHowManyOfAColumnGroupedByItIsOneDistinctCount(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "How many couriers carried parcels?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "couriers", Measure: "count", Column: "courier"}},
		Groups: []string{"courier"}, Limit: 10})
	if err != nil || len(c.Plan.Groups) != 0 || c.Plan.Measures[0].Measure != "distinct:courier" || c.Plan.Limit != 1 {
		t.Fatalf("%v %+v", err, c.Plan)
	}
	ranked, err := checkAgainst(walk14Scope(), "How many parcels did each courier carry?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "parcels", Measure: "count"}},
		Groups: []string{"courier"}, Order: []Order{{Column: "parcels", Desc: true}}, Limit: 6})
	if err != nil || len(ranked.Plan.Groups) != 1 {
		t.Fatalf("%v %+v", err, ranked.Plan)
	}
}

func TestWalk14ATieNamesGroupsByTheQuestionsNoun(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "Which depot has the fewest parcels?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "parcels", Measure: "count"}},
		Groups: []string{"courier"}, Order: []Order{{Column: "parcels"}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	rows := [][]string{{"Ace", "10", "10"}, {"Bolt", "10", "10"}}
	r := &Result{Groups: ReadRows(&c, rows), More: MoreGroups(&c, rows)}
	if got := c.tieText(r, BuildPhrases(&c, BuildNumbers(&c, r))); !strings.HasPrefix(got, "Every depot ties: Ace and Bolt each have 10 parcels") {
		t.Fatalf("%q", got)
	}
	if askedGroup("What is the busiest day?") != "" || askedGroup("Which houses tie?") != "house" {
		t.Fatal("asked group")
	}
}

func TestWalk14AWordsThatCountAPhraseAgainAreRefused(t *testing.T) {
	c, err := checkAgainst(walk14Scope(), "How many different couriers are there?", Plan{Table: "ds_parcels", Measures: []Measure{{Name: "carriers", Measure: "distinct:courier"}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	p := Phrases{"carriers": "6 carriers (counted by courier)"}
	for _, text := range []string{"There were 6 carriers (counted by courier) distinct couriers.", "There were 6 carriers (counted by courier) couriers in the data."} {
		if err := c.checkNounAfter(text, p); err == nil {
			t.Fatalf("passed: %q", text)
		}
	}
	if err := c.checkNounAfter("There were 6 carriers (counted by courier) in the data.", p); err != nil {
		t.Fatal(err)
	}
}

func TestWalk14AMonthOnADayGrainReadsAsTheDaysOfThatMonth(t *testing.T) {
	c, err := checkAgainst(taxiScope(), "Which day of January 2016 had the most rides?", Plan{Table: "ds_nyc_yellow__cube", Grain: "day", Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Groups: []string{"day"}, Filters: []Filter{{Column: "month", Op: "=", Value: "2016-01"}}, Order: []Order{{Column: "rides", Desc: true}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if f := c.Plan.Filters[0]; f.Column != "day" || f.Op != "between" || filterValues(f)[1] != "2016-01-31" {
		t.Fatalf("%+v", c.Plan.Filters)
	}
	feb, _ := Check(taxiScope(), Plan{Table: "ds_nyc_yellow__cube", Grain: "day", Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Filters: []Filter{{Column: "month", Op: "between", Value: []any{"2016-02", "2016-03"}}}, Limit: 1})
	if v := filterValues(feb.Plan.Filters[0]); v[0] != "2016-02-01" || v[1] != "2016-03-31" {
		t.Fatalf("%v", v)
	}
}

func TestWalk14ARowCountTheModelKeptForAThingNoColumnCountsReadsAsTheRowsAndACountedThingIsRefused(t *testing.T) {
	c, _ := Check(walk14Scope(), Plan{Table: "ds_sales", Measures: []Measure{{Name: "sale_lines", Measure: "count"}}, Limit: 1})
	c.unitSeen, c.modelKept = true, true
	if err := CheckAgainstQuestion("How many sales were made?", walk14Scope(), &c); err != nil || c.unitLine != "" ||
		!strings.Contains(strings.Join(c.Notes, " "), "CEAP read sales as sale lines") {
		t.Fatalf("%v %q %q", err, c.unitLine, c.Notes)
	}
	s, _ := Check(walk14Scope(), Plan{Table: "ds_sales", Measures: []Measure{{Name: "sale_lines", Measure: "count"}}, Limit: 1})
	s.unitSeen, s.modelKept = true, true
	var r *Refusal
	if err := CheckAgainstQuestion("How many items were sold?", walk14Scope(), &s); !errors.As(err, &r) || s.unitLine != "" {
		t.Fatalf("a row count got a false no-counter line while qty counts items: %v %q", err, s.unitLine)
	}
}

func TestWalk14AMeaningNamesTheThingACounterCountsNotItsContext(t *testing.T) {
	if got := countedInMeaning("The number of passengers in the ride."); got != "passengers" {
		t.Fatalf("%q", got)
	}
	c, _ := Check(walk14Scope(), Plan{Table: "ds_sales", Measures: []Measure{{Name: "sale_lines", Measure: "count"}}, Limit: 1})
	if c.counterNames("sales") || !c.counterNames("items") {
		t.Fatal("counter names")
	}
	_, err := checkAgainst(walk14Scope(), "Total items sold?", Plan{Table: "ds_sales__cube", Grain: "total", Measures: []Measure{{Name: "sale_lines", Measure: "rows"}}, Limit: 1})
	var r *Refusal
	if !errors.As(err, &r) || !r.Unit {
		t.Fatalf("a total of a thing named only by 'total' passed: %v", err)
	}
}
