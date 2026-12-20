package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

type fakePinner struct {
	n   int
	err error
}

func (f *fakePinner) Job(_ context.Context, label, job, runID, output string, reads []pin.Read, _ map[string]string, _ float64) (pin.Pin, error) {
	f.n++
	p := pin.Pin{Kind: pin.KindJob, Label: label, Job: job, RunID: runID, Output: output, Reads: reads}
	return pin.Pin{ID: pin.Hash(&p)}, f.err
}

func (f *fakePinner) Derived(_ context.Context, label, formula string, inputs []string, _ float64) (pin.Pin, error) {
	f.n++
	p := pin.Pin{Kind: pin.KindDerived, Label: label, Formula: formula, Inputs: inputs}
	return pin.Pin{ID: pin.Hash(&p)}, f.err
}

var now = time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)

func col(name, typ string, distinct, rows, nulls int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: distinct, RowCount: rows, NullCount: nulls, NonNullCount: rows - nulls}
}

func olist() *Input {
	orders := business.Table{Dataset: "orders", Version: 1, Rows: 99441, Key: []string{"order_id"},
		Columns: []dataset.ColumnProfile{col("order_id", "string", 99441, 99441, 0), col("customer_id", "string", 99441, 99441, 0), col("order_status", "string", 8, 99441, 0)}}
	reviews := business.Table{Dataset: "reviews", Version: 1, Rows: 99224, Key: []string{"review_id"},
		Columns: []dataset.ColumnProfile{col("review_id", "string", 99224, 99224, 0), col("order_id", "string", 98673, 99224, 0)}}
	f := home.BuildFamily(business.Group{Main: "orders", Tables: []business.Table{orders, reviews}}, nil)
	recipe, _ := json.Marshal(map[string]any{"data": []pin.Read{{Dataset: "orders", Version: 1, Snapshot: "51"}, {Dataset: "reviews", Version: 1, Snapshot: "81"}},
		"features": []string{"days_to_delivery", "price"}})
	models := []brain.Model{
		{Name: "review-writer", State: "champion", Version: 9, Examples: 98673, Recipe: recipe, Scores: &brain.Scores{}},
		{Name: "low-score-risk", State: "rejected", Version: 3, Examples: 98673, Recipe: recipe, Decider: brain.DeciderRule, Scores: &brain.Scores{}},
		{Name: "repurchase", State: "failed_checks", Version: 2, Examples: 71257, Recipe: recipe},
	}
	actions := []home.Action{
		{ID: "campaign-reviews", Title: "Review campaign", State: home.StateBlocked, Blocked: "no contact column", Model: "review-writer@9"},
		{ID: "status-columns", Title: "Write status columns", State: home.StateSuggested},
	}
	issues := []home.Issue{{ID: "empty:orders:delivered", Label: "No delivered date", Count: 2965, Unit: "orders"}}
	return &Input{Facts: home.Facts{Family: f, Issues: issues, Questions: []business.Fact{{Finding: "a"}, {Finding: "b"}}},
		Actions: actions, Brain: brain.State{Status: brain.StateReady, LearnedAt: "2026-12-14T02:00:00Z", Models: models},
		Learned: true, Mode: "data_only", Findings: 20, Now: now}
}

func paysim() *Input {
	t := business.Table{Dataset: "paysim", Version: 1, Rows: 5000, Columns: []dataset.ColumnProfile{col("step", "bigint", 700, 5000, 0), col("type", "string", 5, 5000, 0), col("name_orig__h", "string", 5000, 5000, 0)}}
	f := home.BuildFamily(business.Group{Main: "paysim", Tables: []business.Table{t}}, nil)
	answers := []packs.Answer{
		{Name: "fraud", State: packs.StateCanLearn, Via: packs.ViaApp, App: "fraud-check"},
		{Name: "dormant-account", State: packs.StateRefused, Reason: "each account has 1 transaction"},
		{Name: "cross-sell", State: packs.StateMissing},
	}
	return &Input{Facts: home.Facts{Family: f, Answers: answers}, Actions: []home.Action{{ID: "install-fraud-check", State: home.StateRunning}},
		Brain:   brain.State{Status: brain.StateReady, LearnedAt: "2026-12-01T02:00:00Z", Models: []brain.Model{{Name: "fraud", State: "no_labels"}}},
		Learned: true, Mode: "data_only", Now: now}
}

func read(t *testing.T, in *Input) Pipeline {
	t.Helper()
	p, err := Read(context.Background(), &fakePinner{}, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func states(cards []Card) string {
	out := make([]string, 0, len(cards))
	for i := range cards {
		out = append(out, cards[i].State)
	}
	return strings.Join(out, ",")
}

func TestOlistCardsShowARunStatePerStep(t *testing.T) {
	p := read(t, olist())
	if got := states(p.ColdStart); got != "done,done,done,attention,done,attention,done,attention" {
		t.Fatal(got)
	}
	if got := states(p.Production); got != "not_run,not_run,not_run,done,done" {
		t.Fatal(got)
	}
	ingest := p.ColdStart[1]
	if ingest.Text != "2 tables ready, 198,665 rows." || ingest.Counts[1].Value != 198665 {
		t.Fatalf("ingest %+v", ingest)
	}
	if c := p.ColdStart[3]; !strings.Contains(c.Text, "2,965 orders") || c.Next == "" || c.Link != "quality" {
		t.Fatalf("clean %+v", c)
	}
	if c := p.ColdStart[7]; c.Text != "2 actions: 1 blocked (no contact column), 1 waits for a person." || c.Next == "" {
		t.Fatalf("policy %+v", c)
	}
	if c := p.ColdStart[5]; !strings.Contains(c.Text, "2 of 3 passed every label check") {
		t.Fatalf("labels %+v", c)
	}
}

func TestPaySimCountsRoutedAndRefusedOutcomesAsTheirOwnLines(t *testing.T) {
	p := read(t, paysim())
	labels := map[string]float64{}
	for _, c := range p.ColdStart[5].Counts {
		labels[c.Label] = c.Value
	}
	if labels["outcome an app learns"] != 1 || labels["outcome CEAP refused to learn"] != 1 || p.ColdStart[5].State != Routed {
		t.Fatalf("step 5 %+v", p.ColdStart[5])
	}
	if c := p.ColdStart[6]; c.State != Routed || c.Counts[0].Label != "app that learns here" || c.Counts[1].Value != 0 || !strings.HasPrefix(c.Text, "Not CEAP's to learn") {
		t.Fatalf("step 6 %+v", c)
	}
	if c := p.ColdStart[0]; len(c.Counts) < 2 || c.Counts[1].Label != "outcome an app learns" {
		t.Fatalf("step 0 %+v", c.Counts)
	}
	if p.ColdStart[3].State != Done || !strings.Contains(p.ColdStart[3].Text, "1 personal column is masked") {
		t.Fatalf("clean %+v", p.ColdStart[3])
	}
	if p.ColdStart[7].State != Done || p.Production[3].State != Attention {
		t.Fatalf("policy %s, remedy %s", p.ColdStart[7].State, p.Production[3].State)
	}
	in := paysim()
	in.Learned, in.Brain = false, brain.State{}
	in.Facts.Answers[0].Label, in.Facts.Answers[1].Label = "fraud", "dormant account"
	p = read(t, in)
	if c := p.ColdStart[5]; c.State != Routed || c.Text != "CEAP builds no labels or features here: an app learns fraud (Fraud check); refused, because it cannot be tested fairly: dormant account." || len(c.Counts) != 2 {
		t.Fatalf("routed only %+v", c)
	}
}

func TestStepsWithoutDataSayWhatToDoNext(t *testing.T) {
	in := olist()
	in.Learned, in.Brain, in.Facts.Questions, in.Actions, in.Goals = false, brain.State{}, nil, nil, 0
	in.Facts.Family.Members[0].Columns, in.Facts.Family.Members[1].Columns = nil, nil
	p := read(t, in)
	if got := states(p.ColdStart); got != "not_run,done,not_run,attention,not_run,not_run,not_run,not_run" {
		t.Fatal(got)
	}
	for i := range p.ColdStart {
		if c := &p.ColdStart[i]; c.State == NotRun && c.Number != 4 && c.Next == "" {
			t.Errorf("step %d says no next step", c.Number)
		}
	}
	in = olist()
	in.Brain.Error = "Glue job failed"
	p = read(t, in)
	if p.ColdStart[5].State != Failed || p.ColdStart[6].State != Blocked || p.ColdStart[7].State != Blocked || !strings.Contains(p.ColdStart[6].Next, "step 5") {
		t.Fatal(states(p.ColdStart))
	}
	in = olist()
	in.Brain.Status = brain.StateLearning
	if p := read(t, in); p.ColdStart[5].State != NotRun || p.ColdStart[5].Text != "Learning now." {
		t.Fatal(p.ColdStart[5].Text)
	}
}

func TestEveryCountCarriesAPinAndAPinErrorStopsTheRead(t *testing.T) {
	for _, in := range []*Input{olist(), paysim()} {
		p := read(t, in)
		for _, c := range append(p.ColdStart, p.Production...) {
			if len(c.Counts) > 3+2 {
				t.Errorf("step %d has %d counts", c.Number, len(c.Counts))
			}
			for _, n := range c.Counts {
				if len(n.Pin) != 64 {
					t.Errorf("step %d %q has no pin", c.Number, n.Label)
				}
			}
		}
	}
	boom := errors.New("boom")
	if _, err := Read(context.Background(), &fakePinner{err: boom}, olist()); !errors.Is(err, boom) {
		t.Fatal(err)
	}
}

var builtRow = regexp.MustCompile(`(?m)^\| (\w+) \| [^|]*\((built|done)`)

func TestAPartialOrMissingStepNeverNamesABuiltMilestone(t *testing.T) {
	plan, err := os.ReadFile("../../../../docs/04-implementation-plan.md")
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]bool{}
	for _, m := range builtRow.FindAllStringSubmatch(string(plan), -1) {
		built[m[1]] = true
	}
	if !built["39a"] || !built["37"] {
		t.Fatalf("plan parse found %v", built)
	}
	for _, s := range Steps {
		if s.Capability != Built && s.Milestone != "" && built[s.Milestone] {
			t.Errorf("step %d %s is %s but milestone %s is built", s.Number, s.Name, s.Capability, s.Milestone)
		}
		if s.Capability != Built && s.Planned == "" {
			t.Errorf("step %d %s says nothing about its missing half", s.Number, s.Name)
		}
	}
	if len(StepsOf(LoopColdStart)) != 8 || len(StepsOf(LoopProduction)) != 5 {
		t.Fatal("8 steps in loop 1, 5 in loop 2")
	}
}

func TestLineageRunsFromTheRecipeToTheActionsThatUseTheModel(t *testing.T) {
	in := olist()
	l, ok := TraceChampion("orders", in.Brain, in.Actions)
	if !ok || l.Model != "review-writer@orders" {
		t.Fatalf("%+v", l)
	}
	var kinds, labels []string
	for _, n := range l.Nodes {
		kinds, labels = append(kinds, n.Kind), append(labels, n.Label)
	}
	if strings.Join(kinds, ",") != "source,source,features,model,action" {
		t.Fatal(kinds)
	}
	if labels[0] != "orders, version 1" || l.Nodes[0].Note != "snapshot 51" || labels[2] != "2 features" || labels[3] != "review-writer, version 9 (champion)" {
		t.Fatal(labels)
	}
	if l.Nodes[4].Note != "blocked: no contact column" || !strings.HasSuffix(l.Nodes[4].Link, "open=campaign-reviews") {
		t.Fatalf("%+v", l.Nodes[4])
	}
	bare := brain.Model{Name: "old", Version: 1, State: "champion"}
	if l := TraceModel("orders", &bare, nil); l.Nodes[0].Label != "source not recorded" || l.Nodes[1].Kind != NodeModel {
		t.Fatalf("%+v", l.Nodes)
	}
	if m, ok := FindModel(in.Brain, "repurchase@orders"); !ok || m.Version != 2 {
		t.Fatal("find by ref")
	}
}

func TestRemedyCardNamesTheModelsThatWaitAndLinksToThem(t *testing.T) {
	in := olist()
	in.Health = map[string]*health.Record{"review-writer@olist": {Gaps: &health.GapsLine{Confirmed: 1}}, "goal@olist": {}}
	in.Waiting = map[string]int{"review-writer@olist": 4, "goal@olist": 4}
	p := read(t, in)
	c := p.Production[3]
	if c.State != Attention || !strings.HasPrefix(c.Text, "2 models wait for a person: goal (rung 4), review-writer (rung 4).") || c.Link != "/models/goal@olist/remedy" {
		t.Fatalf("remedy %+v", c)
	}
	if g := p.Production[2]; g.Link != "/models/review-writer@olist/gaps" {
		t.Fatalf("gaps %+v", g)
	}
}
