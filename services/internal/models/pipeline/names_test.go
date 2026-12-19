package pipeline

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var idPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

type proofFamily struct {
	family home.Family
	plan   *cube.Plan
	index  IndexSpan
	want   map[string]string
}

func member(id, timeCol, from, to string, rows int64, cols ...string) home.Member {
	t := business.Table{Dataset: id, Version: 1, Rows: rows, Time: timeCol}
	for _, c := range append(cols, timeCol) {
		if c == "" {
			continue
		}
		p := dataset.ColumnProfile{Name: c, Type: "string"}
		if c == timeCol && from != "" {
			p.Type, p.Min, p.Max = "timestamp", &from, &to
		}
		t.Columns = append(t.Columns, p)
	}
	return home.Member{Table: t}
}

func sixFamilies() []proofFamily {
	return []proofFamily{
		{family: home.Family{ID: "nyc_yellow", Name: "NYC yellow taxi", Nouns: map[string]string{"nyc_yellow": "ride"}, Kinds: map[string]string{"nyc_yellow": home.KindEvent},
			Members: []home.Member{member("nyc_yellow", "pickup_datetime", "2011-01-01 00:00:00", "2016-12-31 23:59:59", 962_681_221, "tip_amount", "pu_location_id")},
			Labels:  []business.Label{{Dataset: "nyc_yellow", Column: "tip_amount"}}},
			plan: &cube.Plan{Dataset: "nyc_yellow", Shape: cube.ShapeTrip, Rows: 962_681_221},
			want: map[string]string{"t:nyc_yellow": "Rides 2011-2016", "c:cube": "Zone and hour summary", "l:nyc_yellow-tip_amount": "Tip label", "m:label-nyc_yellow-tip_amount": "Tip model (weak)"}},
		{family: home.Family{ID: "ibm_telco_churn", Name: "Telco churn", Nouns: map[string]string{"ibm_telco_churn": "customer"},
			Members: []home.Member{member("ibm_telco_churn", "", "", "", 7_043, "Churn", "tenure", "customerID")}, Labels: []business.Label{{Dataset: "ibm_telco_churn", Column: "Churn"}}},
			plan: &cube.Plan{Dataset: "ibm_telco_churn", Shape: cube.ShapeSnapshot, Rows: 7_043},
			want: map[string]string{"t:ibm_telco_churn": "Customers, one row each", "c:cube": "Segment summary", "l:ibm_telco_churn-Churn": "Churn label"}},
		{family: home.Family{ID: "card_history", Name: "Card history", Nouns: map[string]string{"card_history": "card payment"},
			Members: []home.Member{member("card_history", "trans_date", "2019-01-01", "2020-12-31", 1_296_675, "is_fraud", "amt")}, Labels: []business.Label{{Dataset: "card_history", Column: "is_fraud"}}},
			plan: &cube.Plan{Dataset: "card_history", Shape: cube.ShapeTransaction, Type: "category", Rows: 1_296_675},
			want: map[string]string{"t:card_history": "Card payments 2019-2020", "c:cube": "Type and day summary", "l:card_history-is_fraud": "Fraud label"}},
		{family: home.Family{ID: "fin_account", Name: "Bank accounts", Nouns: map[string]string{"fin_account": "account", "fin_trans": "transaction"},
			Kinds:   map[string]string{"fin_account": home.KindEntity},
			Members: []home.Member{member("fin_account", "date", "1993-01-01", "1997-12-29", 4_500, "account_id"), member("fin_trans", "date", "1993-01-01", "1998-12-31", 1_056_320, "account_id")},
			Group:   business.Group{Links: []business.Link{{From: "fin_trans", To: "fin_account", Column: "account_id"}}}},
			want: map[string]string{"t:fin_account": "Accounts 1993-1997", "t:fin_trans": "Transactions 1993-1998"}},
		{family: home.Family{ID: "paysim_full", Name: "PaySim", Nouns: map[string]string{"paysim_full": "transfer"},
			Members: []home.Member{member("paysim_full", "", "", "", 6_362_620, "step", "isFraud", "type")}, Labels: []business.Label{{Dataset: "paysim_full", Column: "isFraud"}}},
			plan: &cube.Plan{Dataset: "paysim_full", Shape: cube.ShapeTransaction, TimeKind: cube.TimeIndex, Type: "type", Rows: 6_362_620}, index: ReadIndexSpan("step", ptr("1"), ptr("743")),
			want: map[string]string{"t:paysim_full": "Transfers, 743 hours", "c:cube": "Type and hour summary"}},
		{family: home.Family{ID: "hdfs_logs", Name: "HDFS logs", Nouns: map[string]string{"hdfs_logs": "log line"},
			Members: []home.Member{member("hdfs_logs", "ts", "2008-11-09 20:35:18", "2008-11-11 11:16:28", 11_175_629, "level", "template_id")}},
			plan: &cube.Plan{Dataset: "hdfs_logs", Shape: cube.ShapeLog, Rows: 11_175_629},
			want: map[string]string{"t:hdfs_logs": "Log lines 2008", "c:cube": "Template and hour summary"}},
		{family: home.Family{ID: "fresh_upload", Name: "Fresh upload", Members: []home.Member{member("fresh_upload", "", "", "", 10, "a_b")}},
			want: map[string]string{"t:fresh_upload": "Fresh upload"}},
	}
}

func ptr(s string) *string { return &s }

func idsOf(f home.Family) map[string]bool {
	out := map[string]bool{strings.ToLower(f.ID): true}
	for _, m := range f.Members {
		out[strings.ToLower(m.Dataset)] = true
		for i := range m.Columns {
			out[strings.ToLower(m.Columns[i].Name)] = true
		}
	}
	return out
}

func checkCards(t *testing.T, pf proofFamily, pic Picture) map[string]string {
	t.Helper()
	ids := idsOf(pf.family)
	got := map[string]string{}
	for _, lane := range pic.Lanes {
		for i := range lane.Cards {
			c := &lane.Cards[i]
			got[c.ID] = c.Title
			checkText(t, pf.family.ID+" "+c.ID, ids, c.Title, MaxTitle)
			checkText(t, pf.family.ID+" "+c.ID, ids, c.Line, MaxLine)
		}
	}
	return got
}

func checkText(t *testing.T, where string, ids map[string]bool, text string, limit int) {
	t.Helper()
	if text == "" || idPattern.MatchString(text) || ids[strings.ToLower(text)] {
		t.Errorf("%s: text %q reads as an id or is empty", where, text)
	}
	if utf8.RuneCountInString(text) > limit || strings.HasSuffix(text, " ") || strings.HasSuffix(text, "-") || strings.Contains(text, "--") {
		t.Errorf("%s: %q is too long or has an empty span", where, text)
	}
}

func TestTheNamesOverTheProofFamiliesComeFromTheDataNotItsIDs(t *testing.T) {
	weak := 0.58
	for _, pf := range sixFamilies() {
		u := &Understanding{Family: pf.family, Plan: pf.plan, Index: pf.index, CubeBuilt: true, Hidden: map[string]bool{}, Proposals: 3}
		if pf.family.ID == "nyc_yellow" {
			u.Models = []brain.Model{{Name: "label-nyc_yellow-tip_amount", AUC: &weak}}
		}
		got := checkCards(t, pf, DrawUnderstanding(u, "A joined dataset"))
		for id, want := range pf.want {
			if got[id] != want {
				t.Errorf("%s: %s is %q, want %q", pf.family.ID, id, got[id], want)
			}
		}
	}
}

func TestAJoinedDatasetOfAnotherUnitDrawsAsOneCard(t *testing.T) {
	f := sixFamilies()[3].family
	pic := DrawUnderstanding(&Understanding{Family: f, Hidden: map[string]bool{"fin_trans": true}}, "A joined dataset")
	data := pic.Lanes[0].Cards
	if data[1].Title != "A joined dataset" || data[1].Link != "" || len(data[1].EngineerNames) != 0 {
		t.Fatalf("joined card %+v", data[1])
	}
	for _, a := range pic.Arrows {
		if strings.Contains(a.From+a.To, "fin_trans") {
			t.Fatalf("an arrow names the hidden table: %+v", a)
		}
	}
}

func TestNoCardCarriesAStateChip(t *testing.T) {
	u := &Understanding{Family: sixFamilies()[0].family, Hidden: map[string]bool{}, Proposals: 2, Blocking: 1, Story: &cube.Story{Statements: make([]cube.Statement, 6)}, Asked: 4,
		Sources: []cube.Enriched{{Source: cube.Source{ID: "taxi_zones", Title: "NYC zones (TLC)", License: "public domain"}, Status: cube.EnrichProposed}}}
	pic := DrawUnderstanding(u, "A joined dataset")
	lines := []string{}
	for _, lane := range pic.Lanes {
		for _, c := range lane.Cards {
			lines = append(lines, c.Title+" / "+c.Line)
			if c.ID == "s:taxi_zones" && !c.Dashed {
				t.Errorf("a proposed source draws solid: %+v", c)
			}
		}
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{"6 statements, 4 questions asked", "1 finding blocks an answer", "2 actions wait for a person / In Actions", "NYC zones (TLC) / License: public domain"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	for _, chip := range []string{"Done", "Running", "Waiting for you", "Turn on", "Start"} {
		if strings.Contains(all, chip) {
			t.Errorf("a card carries %q:\n%s", chip, all)
		}
	}
}

func TestASourceCardKeepsItsTitleHeadAndSaysItsTermsInWords(t *testing.T) {
	c := sourceCard(&cube.Enriched{Source: cube.Source{ID: "taxi_zone_shapes", Title: "TLC taxi zone polygons, as a lookup of points", License: "https://example.org/terms"}})
	if c.Title != "TLC taxi zone polygons" || c.Line != "Under its owner's terms of use" || !c.Dashed {
		t.Fatalf("card %+v", c)
	}
}

func TestNamesFitTheirLimits(t *testing.T) {
	if got := Fit("A very long title that will not fit in thirty two", 32); utf8.RuneCountInString(got) > 32 || got != "A very long title that will not" {
		t.Fatalf("fit %q", got)
	}
	if Fit("Supercalifragilisticexpialidocious-and-more", 10) != "Supercalif" || JoinWords("id") != "by key" || JoinWords("account_id") != "by account" {
		t.Fatal("fit and join words")
	}
	if s := ReadIndexSpan("tick", ptr("0"), ptr("9")); s.Count != 10 || s.Unit != "steps" || ReadIndexSpan("x", nil, nil).Count != 0 {
		t.Fatalf("span %+v", s)
	}
	if CubeTitle(cube.Plan{Shape: "other"}) != "Summary" || CubeTitle(cube.Plan{Shape: cube.ShapeTransaction, TimeKind: cube.TimeIndex}) != "Hour summary" {
		t.Fatal("cube titles")
	}
}

func TestTheProposalCardNamesTheTopActionAndOutsideDataIsASet(t *testing.T) {
	now := time.Date(2026, 12, 19, 13, 0, 0, 0, time.UTC)
	u := &Understanding{Family: sixFamilies()[0].family, Hidden: map[string]bool{}, Proposals: 3, Now: now, AskedAt: "2026-12-19T10:00:00Z",
		TopAction: "Send busy here now guidance by zone and hour to your dispatch system",
		Loaded:    map[string]time.Time{"nyc_yellow": now.Add(-48 * time.Hour)},
		Models:    []brain.Model{{Name: "label-nyc_yellow-tip_amount", TrainedAt: "2026-12-18T05:00:00Z"}},
		Sources:   []cube.Enriched{{Source: cube.Source{ID: "taxi_zones", Title: "NYC zones", License: "public domain"}, Status: cube.EnrichLoaded}}}
	pic := DrawUnderstanding(u, "A joined dataset")
	lanes := lanesByName(pic)
	if l, ok := lanes[LaneOutside]; !ok || !l.Unordered || l.Cards[0].ID != "s:taxi_zones" {
		t.Fatalf("outside lane %+v", l)
	}
	for _, c := range lanes[LaneRead].Cards {
		if strings.HasPrefix(c.ID, "s:") {
			t.Errorf("a source sits in the read order: %+v", c)
		}
	}
	p := lanes[LaneProposes].Cards[0]
	if p.Title != "3 actions wait for a person" || !strings.HasPrefix(p.Line, "Send busy here now guidance") || len(p.EngineerNames) != 0 || p.EngineerIcon != "" {
		t.Fatalf("proposal card %+v", p)
	}
	table := lanes[LaneData].Cards[0]
	if table.Run == nil || !table.Run.Auto || table.Run.Last != "2026-12-17T13:00:00Z" {
		t.Fatalf("table run %+v", table.Run)
	}
	model := lanes[LanePredict].Cards[len(lanes[LanePredict].Cards)-1]
	if model.Run == nil || model.Run.Next != "Mon 21 Dec 03:00 UTC" || !strings.HasPrefix(model.Run.Trigger, "Every Monday 03:00 UTC") {
		t.Fatalf("model run %+v", model.Run)
	}
	checkRunWords(t, pic)
}

func lanesByName(pic Picture) map[string]DiagramLane {
	out := map[string]DiagramLane{}
	for _, l := range pic.Lanes {
		out[l.Name] = l
	}
	return out
}

func checkRunWords(t *testing.T, pic Picture) {
	t.Helper()
	for _, l := range pic.Lanes {
		for i := range l.Cards {
			c := &l.Cards[i]
			if c.Run == nil || c.Run.Trigger == "" || c.Run.Next == "" {
				t.Errorf("%s has no run words: %+v", c.ID, c.Run)
			}
		}
	}
}

func TestOnlyAChampionCarriesTheGateBadge(t *testing.T) {
	u := &Understanding{Family: sixFamilies()[0].family, Hidden: map[string]bool{}}
	for state, want := range map[string]string{"champion": BadgeGate, "rejected": "", "training": ""} {
		c := modelCard(u, &brain.Model{Name: "fraud", State: state})
		if c.Badge != want || (want == "" && !c.Dashed) {
			t.Errorf("%s: badge %q dashed %v line %q", state, c.Badge, c.Dashed, c.Line)
		}
	}
	if c := modelCard(u, &brain.Model{Name: "fraud", State: "rejected"}); c.Line != "Did not meet the bar; not used" {
		t.Errorf("rejected line %q", c.Line)
	}
}
