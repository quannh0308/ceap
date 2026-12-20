package api

import (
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
	if p.Title == "" || p.Lever != "set_price" || p.Source == nil || p.Source.Quote == "" || p.Source.Title != "uber.com" {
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

func TestTheBriefRangeRunsOverEveryRowOfTheTimeColumn(t *testing.T) {
	lo, hi := "1991-01-02 07:10:00", "2020-03-13 15:31:00"
	m := home.Member{Table: business.Table{Dataset: "card_history", Time: "timestamp",
		Columns: []dataset.ColumnProfile{{Name: "timestamp", Type: "timestamp", Min: &lo, Max: &hi}}}}
	if from, to := fullSpan(m, "1994-09-01", "2020-02-29"); from != "1991-01-02" || to != "2020-03-13" {
		t.Fatalf("range %s to %s", from, to)
	}
	step, last := "1", "743"
	m.Columns[0].Min, m.Columns[0].Max = &step, &last
	if from, to := fullSpan(m, "", ""); from != "" || to != "" {
		t.Fatalf("a step number is no date: %s to %s", from, to)
	}
}
