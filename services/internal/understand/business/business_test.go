package business

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func ptr[T any](v T) *T { return &v }

func col(name, typ string, distinct, nonNull int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: distinct, NonNullCount: nonNull, RowCount: nonNull}
}

func timeCol(name string) dataset.ColumnProfile {
	c := col(name, "string", 900, 1000)
	c.Min = ptr("2018-01-01 10:00:00")
	return c
}

func scoreCol(name string) dataset.ColumnProfile {
	c := col(name, "bigint", 5, 1000)
	c.Mean, c.Min, c.Max = ptr(4.0), ptr("1"), ptr("5")
	return c
}

func shopGroup() Group {
	orders := Table{Dataset: "orders", Version: 1, Key: []string{"order_id"}, Columns: []dataset.ColumnProfile{
		col("order_id", "string", 1000, 1000), col("customer_id", "string", 900, 1000), timeCol("bought_at"), timeCol("delivered_at"),
		col("status", "string", 4, 1000),
	}}
	reviews := Table{Dataset: "reviews", Version: 3, Key: []string{"review_id"}, Columns: []dataset.ColumnProfile{
		col("review_id", "string", 990, 990), col("order_id", "string", 980, 990), scoreCol("score"), timeCol("written_at"),
	}}
	people := Table{Dataset: "people", Version: 2, Key: []string{"customer_id"}, Columns: []dataset.ColumnProfile{
		col("customer_id", "string", 900, 900), col("person_id", "string", 700, 900), col("region", "string", 20, 900),
	}}
	g := Group{Main: "orders", Tables: []Table{orders, reviews, people}}
	g.Links = FindLinks(g.Tables)
	return g
}

var dsRead = regexp.MustCompile(`"ds_[a-z0-9_]+"`)

func TestEveryProbeReadsOnlyThePinnedVersion(t *testing.T) {
	g := shopGroup()
	probes := Probes(g)
	if len(probes) < 4 {
		t.Fatalf("probes = %d, want at least 4", len(probes))
	}
	for _, p := range probes {
		for _, loc := range dsRead.FindAllStringIndex(p.SQL, -1) {
			rest := p.SQL[loc[1]:]
			if !regexp.MustCompile(`^ WHERE _dataset_version = \d+\)`).MatchString(rest) {
				t.Fatalf("unpinned read in %s", p.SQL)
			}
		}
	}
	if !strings.Contains(Pin(g.Table("reviews")), "_dataset_version = 3") {
		t.Fatal("reviews must read version 3")
	}
}

func TestFindLinksFollowsSingleColumnKeys(t *testing.T) {
	links := shopGroup().Links
	want := map[Link]bool{{"reviews", "orders", "order_id"}: true, {"orders", "people", "customer_id"}: true}
	if len(links) != len(want) {
		t.Fatalf("links = %v", links)
	}
	for _, l := range links {
		if !want[l] {
			t.Fatalf("unexpected link %v", l)
		}
	}
}

func TestPickMinority(t *testing.T) {
	tests := []struct {
		name        string
		n, ab, ba   int64
		early, late int64
		first       string
	}{
		{"majority a first", 100, 80, 10, 10, 80, "b"},
		{"majority b first", 100, 10, 80, 10, 80, "a"},
		{"both small, report larger", 100, 3, 7, 7, 3, "b"},
		{"both small, a larger", 100, 7, 3, 7, 3, "a"},
	}
	for _, tt := range tests {
		e, l, f, _ := pickMinority(tt.n, tt.ab, tt.ba, "a", "b")
		if e != tt.early || l != tt.late || f != tt.first {
			t.Errorf("%s: got %d %d %s", tt.name, e, l, f)
		}
	}
}

func TestOrderFactsNeedSupportAndMinority(t *testing.T) {
	ps := [][2]string{{`a."x"`, `a."y"`}, {`a."x"`, `a."z"`}}
	facts := orderFacts("orders", "SQL", ps, [][]string{{"10000", "500", "9000", "50", "10", "20"}})
	if len(facts) != 1 || facts[0].Support != 500 || !strings.Contains(facts[0].Question, "x more than a day before y in 500 rows") {
		t.Fatalf("facts = %+v", facts)
	}
	if orderFacts("orders", "SQL", ps, nil) != nil {
		t.Fatal("no rows gives no facts")
	}
}

func TestMineProfiles(t *testing.T) {
	state := col("state", "string", 27, 1000)
	state.TopValues = []dataset.TopValue{{Value: "SP", Count: 420}, {Value: "RJ", Count: 130}}
	text := col("comment", "string", 800, 1000)
	text.TopValues = []dataset.TopValue{{Value: "the parcel never arrived at my house", Count: 12}}
	price := col("price", "double", 500, 1000)
	price.Mean, price.Max = ptr(5.0), ptr("9000")
	day := timeCol("made_at")
	day.Charts = &dataset.Charts{RowsPerDay: spikeDays()}
	facts := MineProfiles(Table{Dataset: "t", Columns: []dataset.ColumnProfile{state, text, price, day, col("tiny", "string", 3, 10)}})
	kinds := map[string]bool{}
	for _, f := range facts {
		kinds[f.Kind] = true
	}
	for _, k := range []string{"concentration", "repeated_text", "outlier", "spike"} {
		if !kinds[k] {
			t.Errorf("missing %s in %+v", k, facts)
		}
	}
}

func spikeDays() []dataset.DayCount {
	var out []dataset.DayCount
	for i := range 20 {
		out = append(out, dataset.DayCount{Day: "2018-01-" + string(rune('a'+i)), Count: 10})
	}
	out[7].Count = 300
	return out
}

func TestRelationParsers(t *testing.T) {
	people := shopGroup().Table("people")
	if f := repeatProbe(people, "person_id").Facts([][]string{{"700", "150", "17"}}); len(f) != 1 || f[0].Support != 150 {
		t.Fatalf("repeat = %+v", f)
	}
	if f := paretoFacts(people, "person_id", "SQL", [][]string{{"700", "900", "300", "p1"}}); len(f) != 1 || f[0].Kind != "skew" {
		t.Fatalf("pareto = %+v", f)
	}
	rows := [][]string{{"TRANSFER", "500", "0.05", "0.01"}, {"PAYMENT", "500", "0.001", "0.01"}}
	if f := rateFacts(people, "is_fraud", "type", "SQL", rows); len(f) != 1 || !strings.Contains(f[0].Question, "5.0x") || f[0].Support != 25 {
		t.Fatalf("rate = %+v", f)
	}
	rare := [][]string{{"TRANSFER", "100", "0.05", "0.01"}, {"PAYMENT", "500", "0.001", "0.01"}}
	if f := rateFacts(people, "is_fraud", "type", "SQL", rare); f != nil {
		t.Fatalf("5 hits must not be a fact: %+v", f)
	}
	lags := [][]string{{"1", "300", "21.3", "4"}, {"5", "900", "10.7", "4"}}
	f := bestLags("r", "score", [][2]string{{`b."bought"`, `b."delivered"`}, {`a."w"`, `b."d"`}}, "SQL", lags)
	if len(f) != 1 || !strings.Contains(f[0].Question, "21.3 days") {
		t.Fatalf("lags = %+v", f)
	}
}

func TestPickQuestionsKeepsVariety(t *testing.T) {
	var facts []Fact
	for i := range 6 {
		facts = append(facts, Fact{Kind: "contradiction", Score: float64(10 + i)})
	}
	facts = append(facts, Fact{Kind: "skew", Score: 1})
	got := PickQuestions(facts, true)
	if len(got) != 7 || got[2].Kind != "skew" {
		t.Fatalf("got %+v", got)
	}
}

type fakeRunner struct {
	rows map[string][]readout.Row
	err  error
}

func (f fakeRunner) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	for k, v := range f.rows {
		if strings.Contains(sql, k) {
			return v, f.err
		}
	}
	return nil, f.err
}

func TestMineRunsEveryProbe(t *testing.T) {
	q := fakeRunner{rows: map[string][]readout.Row{"count_if(n >= 2)": {{"700", "150", "17"}}}}
	r, err := Mine(context.Background(), q, shopGroup())
	if err != nil || r.Probes == 0 || len(r.Reads) != 3 || len(r.Questions) == 0 {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
	if _, err := Mine(context.Background(), fakeRunner{err: errors.New("down")}, shopGroup()); err == nil {
		t.Fatal("want error")
	}
}

type fakeVersions map[string][]dataset.Dataset

func (f fakeVersions) ListDatasetVersions(_ context.Context, id string) ([]dataset.Dataset, error) {
	return f[id], nil
}

type fakeProfiles map[string][]dataset.ColumnProfile

func (f fakeProfiles) ReadProfile(_ context.Context, id string, _ int) ([]dataset.ColumnProfile, error) {
	return f[id], nil
}

func ready(id string, v int, key ...string) dataset.Dataset {
	return dataset.Dataset{ID: id, Version: v, Status: dataset.StatusReady, Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: key,
		Meanings: map[string]string{key[0]: "id", "order_id": "order"}}}
}

func TestLoadGroupPicksReadyVersionsAndDiscovers(t *testing.T) {
	g := shopGroup()
	versions := fakeVersions{
		"orders":  {{ID: "orders", Version: 2, Status: dataset.StatusProfiling}, ready("orders", 1, "order_id")},
		"reviews": {ready("reviews", 3, "review_id")},
		"people":  {ready("people", 2, "customer_id")},
	}
	profiles := fakeProfiles{"orders": g.Tables[0].Columns, "reviews": g.Tables[1].Columns, "people": g.Tables[2].Columns}
	progs := []program.Version{{DatasetID: "orders", SpecYAML: "joins:\n  r: reviews\n"}}
	s := Sources{Versions: versions, Profiles: profiles, Programs: progs}
	got, err := LoadGroup(context.Background(), s, "orders")
	if err != nil || len(got.Tables) != 2 || got.Table("orders").Version != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	q := fakeRunner{rows: map[string][]readout.Row{"LEFT JOIN": {{"10", "9"}}}}
	all := []dataset.Dataset{ready("people", 2, "customer_id"), ready("smoke_x", 1, "customer_id")}
	got, err = Discover(context.Background(), q, s, got, all)
	if err != nil || len(got.Tables) != 3 || len(got.Links) != 2 {
		t.Fatalf("discovered %+v, err %v", got, err)
	}
	if len(got.Found) != 2 || got.Found[0].Source != LinkProgram || got.Found[0].Column != "order_id" || got.Found[1].Dataset != "people" || got.Found[1].Overlap != 0.9 {
		t.Fatalf("found %+v", got.Found)
	}
	if _, err := LoadTable(context.Background(), s, "missing"); !errors.Is(err, ErrNoReadyVersion) {
		t.Fatalf("err = %v", err)
	}
}

func TestCount(t *testing.T) {
	for in, want := range map[int64]string{7: "7", 1234: "1,234", 96096: "96,096", 1234567: "1,234,567"} {
		if got := count(in); got != want {
			t.Errorf("count(%d) = %s", in, got)
		}
	}
}

func TestPlanNextGivesEveryKindAnAction(t *testing.T) {
	cases := []struct {
		f    Fact
		kind string
		want string
	}{
		{Fact{Kind: "contradiction", Dataset: "orders + reviews", Columns: []string{"written_at", "delivered_at"}}, NextCheck, "written_at >= delivered_at - INTERVAL '1' DAY"},
		{Fact{Kind: "repeat", Columns: []string{"customer_id"}}, NextProgram, "customer-value"},
		{Fact{Kind: "skew", Dataset: "items", Columns: []string{"seller_id"}, Finding: "f"}, NextProgram, "Look after the seller id values in items: f"},
		{Fact{Kind: "relation", Action: "explain"}, NextProgram, "review-request"},
		{Fact{Kind: "relation", Action: "program", Question: "q"}, NextProgram, "Act on the rows where q"},
		{Fact{Kind: "repeated_text", Columns: []string{"description"}}, NextRequest, "Ask the owner for the real description"},
		{Fact{Kind: "outlier", Dataset: "pay"}, NextCheck, "Review the checks of pay"},
	}
	for _, c := range cases {
		n := PlanNext(&c.f, true)
		got := n.Rule + n.Template + n.Goal
		if n.Kind != c.kind || (got != c.want && n.Label != c.want) {
			t.Errorf("%s: got %+v", c.f.Kind, n)
		}
	}
	if n := PlanNext(&Fact{Kind: "relation", Action: "explain", Question: "q"}, false); n.Template == "review-request" || n.Goal != "Act on the rows where q" {
		t.Errorf("no review table: got %+v", n)
	}
}

func TestMineKeepsTheFactsWhenTheScanLimitStopsSomeProbes(t *testing.T) {
	q := fakeRunner{err: errors.New("query x CANCELLED: " + ScanLimitMessage)}
	r, err := Mine(context.Background(), q, shopGroup())
	if err != nil || r.TooLarge == 0 || r.TooLarge != r.Probes {
		t.Fatalf("r = %+v, err = %v", r, err)
	}
}

// Telco had 5 signups on 2025-08-19 and 5 on 2025-10-13, with 1 on the median day: a tie of a handful of rows is
// no spike. A day of 300 rows against a median of 10 still is.
func TestASpikeNeedsMoreThanAHandfulOfRowsAndOneTopDay(t *testing.T) {
	day := dataset.ColumnProfile{Name: "churn_date", Type: "date"}
	small := make([]dataset.DayCount, 0, 20)
	for i := range 20 {
		small = append(small, dataset.DayCount{Day: fmt.Sprintf("2025-08-%02d", i+1), Count: 1})
	}
	small[3].Count, small[11].Count = 5, 5
	day.Charts = &dataset.Charts{RowsPerDay: small}
	if f, ok := mineSpike(Table{Dataset: "telco_subscribers"}, day); ok {
		t.Fatalf("a tie of 5 rows read as a spike: %+v", f)
	}
	small[11].Count = 4
	if _, ok := mineSpike(Table{Dataset: "telco_subscribers"}, day); ok {
		t.Fatal("5 rows read as a spike")
	}
	day.Charts = &dataset.Charts{RowsPerDay: spikeDays()}
	if _, ok := mineSpike(Table{Dataset: "orders"}, day); !ok {
		t.Fatal("300 rows against a median of 10 is a spike")
	}
}
