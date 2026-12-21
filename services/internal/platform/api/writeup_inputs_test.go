package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/domain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

func TestTheServerWiresTheComposerAndTheDomainStep(t *testing.T) {
	w := &writeup.Writer{}
	step := &domain.Step{Picker: &domain.Picker{}, Checker: &domain.Checker{}, Store: &domain.Store{}}
	s := NewServer(config.Config{}, Deps{Writeup: WriteupDeps{Writer: w, Domain: step}})
	if w.Inputs == nil || w.Versions == nil || s.deps.Writeup.Briefs == nil || s.deps.Writeup.Composer != w {
		t.Fatalf("composer not wired: %+v", s.deps.Writeup)
	}
	if s.deps.Writeup.Domains != step.Store || step.Store.Rebuild == nil || step.Checker.Runner == nil {
		t.Fatal("domain step not wired")
	}
	if NewServer(config.Config{}, Deps{}).deps.Writeup.Briefs != nil {
		t.Fatal("no writer must leave the brief unwired")
	}
}

func TestThePracticeTakesItsTitleSourceAndCheckQuestionsFromThePlaybook(t *testing.T) {
	d, ok := playbook.Find("city_taxi")
	if !ok {
		t.Fatal("no city_taxi in the playbook")
	}
	ps := domain.PracticeState{Domain: "city_taxi", Practice: "peak_pricing", Data: writeup.DataInForce, Setter: writeup.SetterNotYou,
		SetterName: "NYC Taxi and Limousine Commission", Checks: []domain.CheckResult{{ID: "peak_charge", Result: "in_force"}, {ID: "price_by_hour", Result: "says_nothing"}}}
	p := briefPractice(&d, ps)
	if p.Title == "" || p.Lever != "set_price" || p.Source == nil || p.Source.Quote == "" || p.Source.Title != "nyc.gov" {
		t.Fatalf("practice %+v", p)
	}
	if len(p.Checks) != 2 || p.Checks[0].Answer == "" || p.Checks[1].Answer != "" {
		t.Fatalf("checks %+v", p.Checks)
	}
	if got := briefDomain(domain.Pick{Domain: "city_taxi", How: domain.StatePicked, Place: "New York"}); got.Title == "" || got.Place != "New York" {
		t.Fatalf("domain %+v", got)
	}
	if got := briefDomain(domain.Pick{Domain: domain.NotRecognised, How: domain.StateNotRecognised}); got.ID != writeup.DomainUnrecognised {
		t.Fatalf("unrecognised %+v", got)
	}
}

func TestTheBriefTablesCarryNounsKeysAndDistinctCounts(t *testing.T) {
	f := home.Family{ID: "fin_account", Nouns: map[string]string{"fin_account": "account"}, Members: []home.Member{{Table: business.Table{
		Dataset: "fin_account", Version: 2, Rows: 4500, Key: []string{"pk"}, Columns: []dataset.ColumnProfile{{Name: "pk", DistinctCount: 4475}}}}}}
	got := briefTables(f, home.Numbers{Tables: []home.TableNumbers{{Dataset: "fin_account", Noun: "accounts", From: "1993-01-01", To: "1997-12-29"}}})
	if len(got) != 1 || got[0].Key != "pk" || got[0].Noun != "accounts" || got[0].From != "1993-01-01" || got[0].Columns[0].Distinct != 4475 {
		t.Fatalf("tables %+v", got)
	}
}

// The brief range runs over the rows of the time column, with stray days left out: TLC 2024 01 holds 2 rides dated
// 2002, 3 dated 2009, 10 on 31 Dec 2023 and 3 on 1 Feb 2024 beside about 95,000 a day. The first card payments of
// 1991, a few a day, are real and stay.
func TestTheBriefRangeLeavesOutStrayDays(t *testing.T) {
	lo, hi := "2002-12-31 22:59:39", "2024-02-01 00:01:15"
	days := []dataset.DayCount{{Day: "2002-12-31", Count: 2}, {Day: "2009-01-01", Count: 3}, {Day: "2023-12-31", Count: 10}}
	for d := 1; d <= 31; d++ {
		days = append(days, dataset.DayCount{Day: fmt.Sprintf("2024-01-%02d", d), Count: 95_000})
	}
	days = append(days, dataset.DayCount{Day: "2024-02-01", Count: 3})
	m := home.Member{Table: business.Table{Dataset: "tlc_2024_01", Time: "tpep_pickup_datetime", Rows: 2_964_624,
		Columns: []dataset.ColumnProfile{{Name: "tpep_pickup_datetime", Type: "timestamp", Min: &lo, Max: &hi, Charts: &dataset.Charts{RowsPerDay: days}}}}}
	got := briefTables(home.Family{Members: []home.Member{m}}, home.Numbers{})
	if got[0].From != "2024-01-01" || got[0].To != "2024-01-31" {
		t.Fatalf("range %s to %s", got[0].From, got[0].To)
	}
	start, end := "1991-01-02 07:10:00", "2020-03-13 15:31:00"
	var card []dataset.DayCount
	for d := 2; d <= 31; d++ {
		card = append(card, dataset.DayCount{Day: fmt.Sprintf("1991-01-%02d", d), Count: 3})
	}
	for d := 1; d <= 28; d++ {
		card = append(card, dataset.DayCount{Day: fmt.Sprintf("1991-02-%02d", d), Count: 2133}, dataset.DayCount{Day: fmt.Sprintf("1991-03-%02d", d), Count: 2133})
	}
	card = append(card, dataset.DayCount{Day: "1991-03-29", Count: 10}, dataset.DayCount{Day: "1991-03-30", Count: 2})
	slices.SortFunc(card, func(a, b dataset.DayCount) int { return strings.Compare(a.Day, b.Day) })
	m.Columns[0] = dataset.ColumnProfile{Name: "tpep_pickup_datetime", Type: "timestamp", Min: &start, Max: &end, Charts: &dataset.Charts{RowsPerDay: card}}
	if from, to, ok := home.DataSpan(m); !ok || from != "1991-01-02" || to != "1991-03-29" {
		t.Fatalf("card range %s to %s", from, to)
	}
	step, last := "1", "743"
	m.Columns[0] = dataset.ColumnProfile{Name: "tpep_pickup_datetime", Min: &step, Max: &last}
	if _, _, ok := home.DataSpan(m); ok {
		t.Fatal("a step number is no date")
	}
}
