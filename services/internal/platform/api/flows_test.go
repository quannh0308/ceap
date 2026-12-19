package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type countingLive struct {
	noLive
	reads int
}

func (c *countingLive) ReadRule(context.Context, string) (pipeline.TriggerState, error) {
	c.reads++
	return pipeline.TriggerState{Found: true, Enabled: true, Expression: "cron(0 3 ? * MON *)"}, nil
}

func flowKinds(body map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, f := range body["flows"].([]any) {
		m := f.(map[string]any)
		out[m["kind"].(string)] = m
	}
	return out
}

func TestGetFlowsDrawsTheFamilysFlowsAndCachesFor10Seconds(t *testing.T) {
	h, _ := newPipelineFixture(t)
	live := &countingLive{}
	h.deps.Flows = live
	h.deps.Now = func() time.Time { return fixedNow }
	srv := NewServer(config.Config{Stage: "dev"}, h.deps)
	out, err := srv.GetFlows(context.Background(), gen.GetFlowsRequestObject{Id: "shop_orders"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	kinds := flowKinds(body)
	if kinds[pipeline.FlowRelearn] == nil || kinds[pipeline.FlowHealthCheck] == nil {
		t.Fatalf("flows %v", body)
	}
	if words := kinds[pipeline.FlowRelearn]["triggers"].([]any)[0].(map[string]any)["words"]; words != "Every Monday 03:00 UTC" {
		t.Fatalf("relearn trigger %v", words)
	}
	reads := live.reads
	if _, err := srv.GetFlows(context.Background(), gen.GetFlowsRequestObject{Id: "shop_orders"}); err != nil || live.reads != reads {
		t.Fatalf("a second read within 10 seconds read AWS again: %d then %d", reads, live.reads)
	}
}

func TestFactsOlderThanAMinuteAreServedWhileOneRefreshRuns(t *testing.T) {
	c := newFlowsCache()
	var mu sync.Mutex
	reads := 0
	gate := make(chan struct{})
	read := func() (pipeline.Input, error) {
		mu.Lock()
		reads++
		n := reads
		mu.Unlock()
		if n == 2 {
			<-gate
		}
		return pipeline.Input{Goals: n}, nil
	}
	for _, at := range []time.Duration{0, 30 * time.Second, 59 * time.Second, 61 * time.Second, 62 * time.Second} {
		in, err := c.readFacts("shop|me", fixedNow.Add(at), read)
		if err != nil || in.Goals != 1 {
			t.Fatalf("at %v got facts %d %v", at, in.Goals, err)
		}
	}
	close(gate)
	waitFor(t, func() bool { in, _ := c.readFacts("shop|me", fixedNow.Add(63*time.Second), read); return in.Goals == 2 })
	if in, _ := c.readFacts("shop|me", fixedNow.Add(20*time.Minute), read); in.Goals != 3 {
		t.Fatalf("facts older than 10 minutes were served: %d", in.Goals)
	}
	if _, ok := c.read("k", fixedNow); ok {
		t.Fatal("an empty cache hit")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the background refresh did not land")
}

func TestOnlyAnAdministratorGetsTheEngineerView(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	if ok, err := canAdminister(r.as("tuan"), "olist_orders"); err != nil || ok {
		t.Fatalf("a scientist got the engineer view: %v %v", ok, err)
	}
	if ok, err := canAdminister(r.as("linh"), "olist_orders"); err != nil || !ok {
		t.Fatalf("the root admin did not: %v %v", ok, err)
	}
}

type refusingQueries struct{ called *bool }

func (q refusingQueries) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	*q.called = true
	return nil, nil
}

var idLike = regexp.MustCompile(`^[a-z0-9_]+$`)

func checkLaneCards(t *testing.T, lane map[string]any) {
	t.Helper()
	for _, c := range lane["cards"].([]any) {
		card := c.(map[string]any)
		for _, text := range []string{card["title"].(string), card["line"].(string)} {
			if idLike.MatchString(text) || strings.Contains(text, "shop_") || text == "" {
				t.Errorf("card text %q reads as an id", text)
			}
		}
		if _, ok := card["state"]; ok {
			t.Errorf("card %v carries a state", card)
		}
	}
}

func TestGetUnderstoodRunsNoQueryAndShowsNoTableID(t *testing.T) {
	h, _ := newPipelineFixture(t)
	called := false
	h.deps.Readouts.Queries = refusingQueries{called: &called}
	h.deps.Pins = nil
	code, body := serve(t, h.deps, http.MethodGet, "/families/shop_orders/understood", "")
	if code != http.StatusOK || called {
		t.Fatalf("code %d called %v body %v", code, called, body)
	}
	lanes := body["lanes"].([]any)
	names := []string{}
	for _, l := range lanes {
		lane := l.(map[string]any)
		names = append(names, lane["name"].(string))
		checkLaneCards(t, lane)
	}
	if strings.Join(names, "|") != "Your data|What CEAP read|What CEAP can predict|What CEAP proposes" {
		t.Fatalf("lanes %v", names)
	}
	first := lanes[0].(map[string]any)["cards"].([]any)[0].(map[string]any)
	run, ok := first["run"].(map[string]any)
	if !ok || run["auto"] != true || run["trigger"] != "When you load a new version" || run["next"] == "" {
		t.Fatalf("the table card says how it runs: %v", first)
	}
}

func TestAnOutcomeModelReadsItsAUCAndWhetherTheRuleDecides(t *testing.T) {
	m := outcomeModel("label-x-churn", map[string]any{"auc": 0.61, "ruleAuc": 0.7})
	if m.AUC == nil || *m.AUC != 0.61 || m.Decider != "rule" {
		t.Fatalf("model %+v", m)
	}
	if m := outcomeModel("y", map[string]any{}); m.AUC != nil || m.Decider != "" {
		t.Fatalf("no auc %+v", m)
	}
}

func TestARunSummaryCarriesItsCostAndDuration(t *testing.T) {
	r := store.Run{RunID: "r1", StartedAt: fixedNow, ApprovedAt: fixedNow.Add(time.Hour), FinishedAt: fixedNow.Add(70 * time.Minute), CostUSD: 0.25, HasCost: true}
	s := summariseRun(&r)
	if s.CostUsd == nil || *s.CostUsd != 0.25 || s.DurationSeconds == nil || *s.DurationSeconds != 600 {
		t.Fatalf("summary %+v", s)
	}
}
