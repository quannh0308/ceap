package portfolio

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type fakePins struct {
	err     error
	derived []string
}

func (f *fakePins) Job(_ context.Context, label, job, runID, output string, _ []pin.Read, _ map[string]string, value float64) (pin.Pin, error) {
	p := pin.Pin{Kind: pin.KindJob, Label: label, Job: job, RunID: runID, Output: output, Value: &value}
	p.ID = pin.Hash(&p)
	return p, f.err
}

func (f *fakePins) Derived(_ context.Context, label, formula string, inputs []string, value float64) (pin.Pin, error) {
	f.derived = append(f.derived, formula)
	p := pin.Pin{Kind: pin.KindDerived, Label: label, Formula: formula, Inputs: inputs, Value: &value}
	p.ID = pin.Hash(&p)
	return p, nil
}

func f64(v float64) *float64 { return &v }

var passed = json.RawMessage(`{"checks":[{"name":"positives","passed":true,"detail":"ok"}]}`)

func sampleActions() []home.Action {
	return []home.Action{
		{ID: home.ActionWatchLate, Title: "Watch open orders", State: "suggested", Count: 52, Unit: "orders", Model: "rule: " + brain.RuleOf("low-score-risk"), ExpectedValue: f64(31.1064), Chance: f64(0.5982), OutcomeUnit: "bad reviews spotted early"},
		{ID: "campaign-reviews", Title: "Review campaign", State: "running", Note: home.TestRun, Model: "review-writer@12", ExpectedValue: f64(51.4), OutcomeUnit: "people who write a review"},
	}
}

func TestLearnedRows(t *testing.T) {
	low := brain.Model{Name: "low-score-risk", Version: 12, State: "rejected", Decider: "rule", GainAtTop: f64(0.0279), Scores: &brain.Scores{}, Trust: passed}
	writer := brain.Model{Name: "review-writer", Version: 12, State: "champion", Decider: "model", GainAtTop: f64(0.2007), Scores: &brain.Scores{}, Trust: passed}
	repeat := brain.Model{Name: "repurchase", Version: 12, State: "rejected", GainAtTop: f64(-0.3187), Trust: passed}
	failed := brain.Model{Name: "x", Version: 3, State: "failed_checks", Trust: json.RawMessage(`{"checks":[{"name":"negatives","passed":false,"detail":"6 in the train split"}]}`)}
	actions := sampleActions()
	cases := []struct {
		m       brain.Model
		verdict string
		stake   string
		health  string
	}{
		{low, "The rule decides; Watch open orders would use it and has not started. The model finds 2.8% more than the rule (a relative gain), and the bar is 10%.", "about 31 bad reviews spotted early in the 52 orders open now, one 60-day window (about 3.6 a week): 52 orders × 59.8% average chance of the outcome", NotMonitored},
		{writer, "Not in use: its action is blocked (no contact column", "0: the action is blocked", NotMonitored},
		{repeat, "The rule decides, and no action uses it yet.", noActionReason, NotMonitored},
		{failed, "Not trusted yet: version 3 failed its label checks (the health badge says which).", noActionReason, Attention},
	}
	p := &fakePins{}
	rows := []Row{}
	for _, c := range cases {
		r, err := Learned(context.Background(), p, "olist", nil, &c.m, actions)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(r.Verdict, c.verdict) || !strings.HasPrefix(r.AtStake.Text, c.stake) || r.Health.State != c.health {
			t.Errorf("%s: %+v", c.m.Name, r)
		}
		rows = append(rows, r)
	}
	if len(p.derived) != 1 || p.derived[0] != "52 orders × 59.8% average chance of the outcome" || rows[0].AtStake.Pin == "" {
		t.Fatalf("at stake pin %v %+v", p.derived, rows[0].AtStake)
	}
	Sort(rows)
	if rows[0].Name != "low-score-risk" || rows[1].Name != "review-writer" {
		t.Fatalf("order %s %s", rows[0].Name, rows[1].Name)
	}
	if _, err := Learned(context.Background(), &fakePins{err: errors.New("boom")}, "olist", nil, &low, actions); err == nil {
		t.Fatal("want pin error")
	}
}

func TestChampionWithoutActionAndNoExpected(t *testing.T) {
	m := brain.Model{Name: "goal", Version: 2, State: "champion", Decider: "model", GainAtTop: f64(0.109), Scores: &brain.Scores{}}
	r, _ := Learned(context.Background(), &fakePins{}, "olist", nil, &m, nil)
	if !strings.HasPrefix(r.Verdict, "Champion: 10.9% better") {
		t.Fatal(r.Verdict)
	}
	a := []home.Action{{ID: "c", Model: "goal@2", State: "running"}}
	r, _ = Learned(context.Background(), &fakePins{}, "olist", nil, &m, a)
	if r.Verdict != "In use: 10.9% better than the rule." || !strings.HasPrefix(r.AtStake.Text, "Not counted") {
		t.Fatalf("%+v", r)
	}
	if WindowDays(&home.Action{ID: "c"}) != DefaultWindow || Blocked(&home.Action{Blocked: "x"}) != "x" {
		t.Fatal("window and blocked")
	}
}

func TestProgramRow(t *testing.T) {
	view := registry.View{Name: "response-propensity", Versions: []registry.Version{
		{Version: 4, Trust: `{"checks":[{"name":"negatives","passed":false,"detail":"6 in the train split"}]}`},
		{Version: 5, Trust: `{"checks":[{"name":"negatives","passed":false,"detail":"6 in the train split"}]}`},
	}}
	r := Program("olist-review-request", view)
	if r.Verdict != "Not trusted yet: it learned from simulated answers, and version 5 failed its label checks (the health badge says which)." || r.Health.State != Attention || r.Trust.Trusted {
		t.Fatalf("%+v", r)
	}
	r = Program("p", registry.View{Name: "m", Champion: &registry.Version{Version: 1}, Versions: []registry.Version{{Version: 1}}})
	if !strings.HasPrefix(r.Verdict, "In use for p") {
		t.Fatal(r.Verdict)
	}
	if r = Program("p", registry.View{Name: "m"}); r.Verdict != "No version is in use yet." {
		t.Fatal(r.Verdict)
	}
	if FailedChecks(json.RawMessage(`nope`)) != nil {
		t.Fatal("bad trust")
	}
}
