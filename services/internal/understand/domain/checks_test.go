package domain

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func TestEveryPlaybookCheckNamesARuleOfItsKind(t *testing.T) {
	all, err := playbook.Domains()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range all {
		for _, p := range d.Practices {
			for _, c := range p.Checks {
				r, ok := Rules[c.Rule]
				if !ok || r.Plan != (c.Plan != nil) {
					t.Errorf("%s/%s/%s: rule %q is missing or reads the other kind of check", d.ID, p.ID, c.ID, c.Rule)
				}
			}
		}
	}
}

func TestEveryPlaybookPlanPassesThe47Check(t *testing.T) {
	d, _ := playbook.Find("city_taxi")
	plan := *d.Practices[0].Checks[0].Plan
	plan.Table = "ds_nyc_yellow__cube"
	if _, err := askceap.Check(taxiScope(), plan); err != nil {
		t.Fatal(err)
	}
}

func devHours() [][]string {
	return [][]string{hourRow(4, 5_047_151, 3.25, 1.268), hourRow(9, 30_000_000, 4.63, 0.80), hourRow(19, 44_594_522, 4.24, 0.874)}
}

func nycInput(t *testing.T) *CheckInput {
	f := readFixture(t, "nyc_yellow")
	return &CheckInput{Pick: Pick{Family: "nyc_yellow", Domain: "city_taxi", Place: "New York"}, Role: f.role(), Scope: taxiScope(),
		Main: "nyc_yellow", Answers: f.answers()}
}

func TestNYCPeakPricingIsAlreadyInForceAndNotYoursToSet(t *testing.T) {
	b := &fakeBudget{}
	r := &fakeRunner{rows: devHours(), scanned: 1 << 20, pending: 2}
	states, err := (&Checker{Runner: r, Budget: b, Sleep: noSleep}).CheckPractices(context.Background(), nycInput(t))
	if err != nil {
		t.Fatal(err)
	}
	peak := states[0]
	if peak.Practice != "peak_pricing" || peak.Data != DataInForce || peak.Setter != SetterNotYou || peak.SetterName != "NYC Taxi and Limousine Commission" {
		t.Fatalf("peak pricing %+v", peak)
	}
	want := readFixture(t, "nyc_yellow").Practices[0]
	for i, c := range peak.Checks {
		if c.ID != want.Checks[i].ID || c.Result != want.Checks[i].Result {
			t.Errorf("check %d: %s %s, want %s %s", i, c.ID, c.Result, want.Checks[i].ID, want.Checks[i].Result)
		}
	}
	if !reflect.DeepEqual(peak.Checks[0].Numbers, want.Checks[0].Numbers) || !reflect.DeepEqual(peak.Checks[1].Numbers, want.Checks[1].Numbers) {
		t.Fatalf("numbers %v %v, want %v %v", peak.Checks[0].Numbers, peak.Checks[1].Numbers, want.Checks[0].Numbers, want.Checks[1].Numbers)
	}
	if peak.Checks[2].Strength != cube.StrengthEstimated || Chip(peak) != "Already in force · Not yours to set" {
		t.Fatalf("past change %+v chip %q", peak.Checks[2], Chip(peak))
	}
	if len(r.sqls) != 1 || !strings.Contains(r.sqls[0], "grain = 'hour_day'") || b.reserved != askceap.CubeReserveUSD || b.settled != prices.AthenaUSD(10<<20) {
		t.Fatalf("sql %v budget %+v", r.sqls, b)
	}
}

func TestTheOtherTaxiPracticesOnTheDevAnswers(t *testing.T) {
	states, err := (&Checker{Runner: &fakeRunner{rows: devHours()}, Sleep: noSleep}).CheckPractices(context.Background(), nycInput(t))
	if err != nil {
		t.Fatal(err)
	}
	alerts, rate := states[1], states[2]
	if alerts.Data != DataAgrees || alerts.Setter != SetterYou || alerts.Checks[0].Numbers["slowest_mph"] != 10.5 {
		t.Fatalf("rider alerts %+v", alerts)
	}
	if rate.Data != DataNotChecked || rate.Setter != SetterYou || len(rate.Checks) != 0 {
		t.Fatalf("rate your ride %+v", rate)
	}
}

func TestAPlanCheckThatCannotRunIsNotChecked(t *testing.T) {
	in := nycInput(t)
	in.Answers = nil
	for name, c := range map[string]*Checker{
		"no runner":     {},
		"start error":   {Runner: &fakeRunner{err: errors.New("athena down")}},
		"over budget":   {Runner: &fakeRunner{}, Budget: &fakeBudget{refuse: true}},
		"runs too long": {Runner: &fakeRunner{pending: 100}, Sleep: noSleep, Wait: 1},
	} {
		states, err := c.CheckPractices(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if states[0].Data != DataNotChecked || states[0].Checks[0].Result != ResultFailed || states[0].Checks[1].Result != ResultFailed {
			t.Errorf("%s: %+v", name, states[0])
		}
	}
	in.Scope = nil
	states, _ := (&Checker{Runner: &fakeRunner{}}).CheckPractices(context.Background(), in)
	if states[0].Checks[0].Reason != ReasonNoCube {
		t.Fatalf("no cube %+v", states[0].Checks[0])
	}
}

func TestAPlanTheCubeRefusesFails(t *testing.T) {
	in := nycInput(t)
	in.Scope.Tables[0].Measures = []string{"fare_amount"}
	states, err := (&Checker{Runner: &fakeRunner{}}).CheckPractices(context.Background(), in)
	if err != nil || states[0].Checks[0].Result != ResultFailed || !strings.Contains(states[0].Checks[0].Reason, "derived") {
		t.Fatalf("%+v %v", states[0].Checks[0], err)
	}
}

func TestOtherAndNotRecognisedGetNoPractice(t *testing.T) {
	for _, d := range []string{Other, NotRecognised} {
		states, err := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: d}})
		if err != nil || states != nil {
			t.Fatalf("%s: %v %v", d, states, err)
		}
	}
}

func TestTheFixtureFamiliesUnderTheirDomains(t *testing.T) {
	for family, domain := range map[string]string{"card_history": "card_payments", "paysim_full": "mobile_money", "hdfs_1b": "system_logs", "telco_subscribers": "telecom_subscribers"} {
		f := readFixture(t, family)
		states, err := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: domain}, Role: f.role(), Answers: f.answers()})
		if err != nil || len(states) < 2 {
			t.Fatalf("%s: %v %v", family, states, err)
		}
		t.Logf("%s: %s %s %s / %s %s", family, states[0].Practice, states[0].Data, states[0].Setter, states[1].Practice, states[1].Data)
	}
}

func TestCardStepUpAgreesForARiskLead(t *testing.T) {
	f := readFixture(t, "card_history")
	states, _ := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: "card_payments"}, Role: f.role(), Answers: f.answers()})
	if s := states[0]; s.Data != DataAgrees || s.Setter != SetterYou || s.Checks[0].Numbers["times"] != 12.8 {
		t.Fatalf("step up %+v", s)
	}
	if s := states[1]; s.Data != DataNotChecked || s.Setter != SetterYou {
		t.Fatalf("velocity %+v", s)
	}
}

func TestMobileMoneyLimitsAgreeOnPaySim(t *testing.T) {
	f := readFixture(t, "paysim_full")
	states, _ := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: "mobile_money"}, Role: f.role(), Answers: f.answers()})
	if s := states[0]; s.Data != DataAgrees || s.Checks[0].Numbers["riskiest_high"] != 100_000_000 {
		t.Fatalf("limits %+v", s)
	}
}

func TestLogsAlertingAgreesOnHdfs(t *testing.T) {
	f := readFixture(t, "hdfs_1b")
	states, _ := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: "system_logs"}, Role: f.role(), Answers: f.answers()})
	if s := states[0]; s.Data != DataAgrees || s.Checks[0].Numbers["of_level"] != 98.2 || s.Setter != SetterYou {
		t.Fatalf("slo alerting %+v", s)
	}
}

func TestTelcoRetentionOfferShipsWithNoCheck(t *testing.T) {
	retention, _ := cube.PickRole(cube.ShapeSnapshot, "retention_lead", cube.RolesShape)
	states, _ := (&Checker{}).CheckPractices(context.Background(), &CheckInput{Pick: Pick{Domain: "telecom_subscribers"}, Role: retention})
	if s := states[0]; s.Practice != "retention_offer" || s.Data != DataNotChecked || s.Setter != SetterYou || len(s.Checks) != 0 {
		t.Fatalf("retention %+v", s)
	}
	if Chip(states[0]) != "Industry practice, not checked on your data · Yours to set" {
		t.Fatalf("chip %q", Chip(states[0]))
	}
}

func TestAnUnknownRuleIsAnError(t *testing.T) {
	if _, err := (&Checker{}).runCheck(context.Background(), &CheckInput{}, playbook.Check{ID: "x", Rule: "free text"}); err == nil {
		t.Fatal("want an error")
	}
}
