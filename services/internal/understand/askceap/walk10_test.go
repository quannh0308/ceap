package askceap

import (
	"encoding/json"
	"strings"
	"testing"
)

func walk10Scope() *Scope {
	zones := []Column{{Name: "dropoff_zone", Type: "string", Distinct: 261, Values: []string{"LaGuardia Airport", "JFK Airport"}, Words: "dropoff zone"}}
	return &Scope{
		Family: "walk10", Unit: "ops", CubeAt: "2026-12-21T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_weather_central_park", Dataset: "weather_central_park", Version: 2, Noun: "observation", Rows: 57510, PeopleFree: true, MainTime: "date", Series: "element", Reading: "data_value",
				Columns: []Column{{Name: "date", Type: "bigint", Time: true, DayNumber: true, Distinct: 57510}, {Name: "element", Type: "string", Distinct: 59, Values: []string{"PRCP", "TMAX", "TMIN", "SNOW"}},
					{Name: "data_value", Type: "bigint", Distinct: 2056}}},
			{Name: "ds_tlc_slice__cube", Dataset: "tlc_slice", Version: 2, Cube: true, Shape: "trip", Noun: "rides", Time: "tpep_pickup_datetime", Counts: []string{"card", "cash"},
				ByValue: []string{"payment_type"}, Columns: []Column{{Name: "month", Type: "string"}, {Name: "kind", Type: "string"}, {Name: "band", Type: "string"}}},
			{Name: "ds_tlc_2024_01", Dataset: "tlc_2024_01", Version: 2, Noun: "taxi trip", Rows: 2964624,
				Columns: append([]Column{{Name: "tpep_pickup_datetime", Type: "timestamp", Time: true}, {Name: "do_location_id", Type: "int", Distinct: 261}}, zones...),
				Links:   []Lookup{{Name: "dropoff zones", Dataset: "tlc_zones", Version: 1, On: "do_location_id", Key: `CAST("location_id" AS bigint)`, Prefix: "dropoff_", Columns: zones}}},
			{Name: "ds_online_retail_full", Dataset: "online_retail_full", Version: 2, Noun: "order line", Rows: 1067371, MainTime: "invoice_date",
				Columns: []Column{{Name: "invoice_date", Type: "timestamp", Time: true, Distinct: 47000}, {Name: "customer_id", Type: "double", Distinct: 5942, Hidden: true},
					{Name: "invoice", Type: "string", Distinct: 53628}}},
		},
	}
}

func checkWalk10(t *testing.T, text string, p Plan) Checked {
	t.Helper()
	s := walk10Scope()
	c, err := Check(s, p)
	if err == nil {
		err = CheckAgainstQuestion(text, s, &c)
	}
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestWalk10RainyNamesRain(t *testing.T) {
	c := checkWalk10(t, "Number of rainy days in Central Park in 2023", Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "rainy_days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 0.0}, {Column: "element", Op: "=", Value: "PRCP"}, {Column: "year:date", Op: "=", Value: "2023"}}})
	if !strings.Contains(strings.Join(c.everydayNotes("Number of rainy days in Central Park in 2023"), " "), "read rain") {
		t.Fatalf("%v", c.everydayNotes("Number of rainy days in Central Park in 2023"))
	}
	if namesWord("brain scans", "rain") || !namesWord("it rained", "rain") {
		t.Fatal("a word inside another word, or its past form, read wrong")
	}
}

func TestWalk10ADegreeNamesItsStoredTenths(t *testing.T) {
	text := "How many days in 2023 had a maximum temperature above 30 degrees in Central Park?"
	c := checkWalk10(t, text, Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count", Column: "date"}}, Limit: 1,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 300.0}, {Column: "date", Op: "between", Value: []any{20230101.0, 20231231.0}}, {Column: "element", Op: "=", Value: "TMAX"}}})
	r := &Result{Groups: []Group{{Values: map[string]float64{"days": 33}, Rows: 33}}}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	if p["data_value_300"] != "30.0 °C" || p["date_2023"] != "2023" || p["date_20230101"] != "" {
		t.Fatalf("%q", p)
	}
	if got := ReadAs(&c); !strings.Contains(got, "data value is over 30.0 °C") {
		t.Fatalf("%q", got)
	}
	if _, err := Check(walk10Scope(), Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 300.0}, {Column: "element", Op: "=", Value: "SNOW"}}}); err != nil {
		t.Fatal(err)
	}
	snow, _ := Check(walk10Scope(), Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 300.0}, {Column: "element", Op: "=", Value: "SNOW"}}})
	if err := CheckNamedNumbers("days with over 30 mm of snow", &snow); err == nil {
		t.Fatal("snow is kept whole, so 300 does not name 30")
	}
}

func TestWalk10AWholeYearOfDayNumbersIsNamedAsTheYear(t *testing.T) {
	c := checkWalk10(t, "What was the total rainfall in Central Park in 2023?", Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "total_rainfall", Measure: "sum", Column: "data_value"}}, Limit: 1,
		Filters: []Filter{{Column: "date", Op: "between", Value: []any{20230101.0, 20231231.0}}, {Column: "element", Op: "=", Value: "PRCP"}}})
	r := &Result{Groups: []Group{{Values: map[string]float64{"total_rainfall": 15066}, Rows: 365}}}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	if got := FillCode(DefaultText(&c, r), p); strings.Contains(got, "1 Jan") || !strings.Contains(got, "2023") {
		t.Fatalf("%q %q", got, p)
	}
	if _, ok := periodOf(Filter{Column: "date", Op: "between", Value: []any{20230101.0, 20230615.0}}); ok {
		t.Fatal("half a year read as a whole year")
	}
}

func TestWalk10ACountOnTheByValueGrainSaysWhereItIsKept(t *testing.T) {
	_, err := Check(walk10Scope(), Plan{Table: "ds_tlc_slice__cube", Grain: GrainByValue, Measures: []Measure{{Name: "card_rides", Measure: "card"}}, Limit: 1,
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "month", Op: "=", Value: "2012-05"}}})
	if err == nil || !strings.Contains(err.Error(), "measure card on a grain without byKind") {
		t.Fatalf("%v", err)
	}
}

func TestWalk10ADropoffZoneIsReadThroughItsLink(t *testing.T) {
	c := checkWalk10(t, "How many rides ended at LaGuardia Airport?", Plan{Table: "ds_tlc_2024_01", Measures: []Measure{{Name: "rides", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "dropoff_zone", Op: "=", Value: "LaGuardia Airport"}}})
	sql := Render(&c).SQL
	if !strings.Contains(sql, `max("zone") AS "dropoff_zone"`) || !strings.Contains(sql, `ON c.do_location_id = z.k`) || !strings.Contains(sql, `z."dropoff_zone" = 'LaGuardia Airport'`) {
		t.Fatal(sql)
	}
	if got := ReadAs(&c); !strings.Contains(got, "dropoff zone is LaGuardia Airport") {
		t.Fatalf("%q", got)
	}
	p := Phrases{"rides": "29,754 rides after the clean rules (1,702 taxi trips left out)"}
	if err := c.checkNounAfter("There were 29,754 rides after the clean rules (1,702 taxi trips left out) taxi trips with dropoff zone LaGuardia Airport.", p); err == nil {
		t.Fatal("the noun after a cleaned count passed")
	}
	if err := c.checkNounAfter("There were 29,754 rides after the clean rules (1,702 taxi trips left out) with dropoff zone LaGuardia Airport.", p); err != nil {
		t.Fatal(err)
	}
}

func TestWalk10AHiddenIDIsListedAsSomethingToCount(t *testing.T) {
	body, _ := json.Marshal(promptScope(walk10Scope()))
	if !strings.Contains(string(body), `"distinct":["customers"]`) || strings.Contains(string(body), `"name":"customer_id"`) {
		t.Fatal(string(body))
	}
	c := checkWalk10(t, "How many distinct customers bought in 2010?", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "customers", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "year:invoice_date", Op: "=", Value: "2010"}}})
	if sql := Render(&c).SQL; !strings.Contains(sql, `COUNT(DISTINCT c."customer_id")`) || !strings.Contains(sql, "HAVING COUNT(*) >= 20") {
		t.Fatal(sql)
	}
}
