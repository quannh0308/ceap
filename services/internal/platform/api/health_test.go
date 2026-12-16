package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
)

type memHealth struct {
	records map[string][]health.Record
	ready   map[string]string
	runs    map[string]int
	cost    float64
	skip    map[string]string
}

func newMemHealth() *memHealth {
	return &memHealth{records: map[string][]health.Record{}, ready: map[string]string{}, runs: map[string]int{}, skip: map[string]string{}}
}

func (m *memHealth) ListHealth(_ context.Context, ref string) ([]health.Record, error) {
	return m.records[ref], nil
}

func (m *memHealth) ReadSkip(_ context.Context, f string) (string, error) { return m.skip[f], nil }

func (m *memHealth) MarkReady(_ context.Context, f, at string) error {
	if at > m.ready[f] {
		m.ready[f] = at
	}
	return nil
}

func (m *memHealth) LastReady(_ context.Context, f string) (string, error) { return m.ready[f], nil }

func (m *memHealth) MonthCost(context.Context, string, time.Time) (float64, error) {
	return m.cost, nil
}

func (m *memHealth) ReserveRun(_ context.Context, f string, _ time.Time, maxRuns int) (bool, error) {
	if m.runs[f] >= maxRuns {
		return false, nil
	}
	m.runs[f]++
	return true, nil
}

func (m *memHealth) PutSkip(_ context.Context, f, reason string, _ time.Time) error {
	m.skip[f] = reason
	return nil
}

type recordStarts struct{ jobs []string }

func (r *recordStarts) StartBrain(_ context.Context, job string, _ brain.Plan) error {
	r.jobs = append(r.jobs, job)
	return nil
}

func TestModelHealthShowsTheNewestRecordWithPins(t *testing.T) {
	h, pins := newPipelineFixture(t)
	mem := newMemHealth()
	n, ks, nks, prev := 3000, 0.31, 0.04, 1
	mem.records["repurchase@shop_orders"] = []health.Record{
		{Ref: "repurchase@shop_orders", DataVersion: 2, State: "watch", Reason: "flagged once", Drift: health.Drift{Records: &n}},
		{Ref: "repurchase@shop_orders", DataVersion: 3, Replay: "planted", RunID: "jr_1", State: "attention", Reason: "the same flag on 2 data versions in a row: drift:days_to_delivery",
			Versions: map[string]int{"shop_orders": 1}, Drift: health.Drift{Records: &n, Features: []health.Feature{{Feature: "days_to_delivery", Kind: "continuous", PSI: 0.4, NullPSI: 0.02, KS: &ks, NullKS: &nks, State: "drifted", Bins: []string{"a"}, RefShares: []float64{1}, NowShares: []float64{1}}}},
			Shadow: health.Shadow{Challenger: &prev, Scored: 3000, Points: []health.Point{{DataVersion: 2, ChallengerVersion: &prev, Records: 900, Positives: 80}}},
			Skew:   map[string]health.Skew{"days_late": {PSI: 1.2, Skewed: true}}}}
	h.deps.Health = HealthDeps{Store: mem}
	index, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = index
	code, body := serve(t, h.deps, http.MethodGet, "/models/repurchase@shop_orders/health", "")
	if code != http.StatusOK || body["state"] != "attention" || !strings.HasPrefix(body["verdict"].(string), "Needs attention on data version 3 (planted)") {
		t.Fatalf("code %d body %v", code, body)
	}
	if len(body["steps"].([]any)) != 5 || len(body["series"].([]any)) != 2 || len(body["points"].([]any)) != 1 || len(body["skew"].([]any)) != 1 {
		t.Fatalf("body %v", body)
	}
	f := body["features"].([]any)[0].(map[string]any)
	if f["state"] != "drifted" || f["pin"] == "" || f["label"] != "Days from purchase to delivery" {
		t.Fatalf("feature %v", f)
	}
	raw := pins.items[f["pin"].(string)]
	if !strings.Contains(string(raw), `"job":"monitor"`) || !strings.Contains(string(raw), "jr_1") {
		t.Fatalf("pin %s", raw)
	}
	code, rows := serve(t, h.deps, http.MethodGet, "/models", "")
	line := rows["items"].([]any)[0].(map[string]any)["health"].(map[string]any)
	if code != http.StatusOK || line["state"] != "attention" || line["link"] != "/models/repurchase@shop_orders/health" {
		t.Fatalf("code %d line %v", code, line)
	}
}

func TestModelWithNoMonitorRunIsNotMonitoredYet(t *testing.T) {
	h, _ := newPipelineFixture(t)
	h.deps.Health = HealthDeps{Store: newMemHealth()}
	code, body := serve(t, h.deps, http.MethodGet, "/models/repurchase@shop_orders/health", "")
	if code != http.StatusOK || body["verdict"] != health.NotYet || body["steps"].([]any)[0].(map[string]any)["state"] != "not_run" {
		t.Fatalf("code %d body %v", code, body)
	}
	if code, _ := serve(t, h.deps, http.MethodGet, "/models/repurchase@shop_orders/drift", ""); code != http.StatusNotFound {
		t.Fatalf("drift code %d", code)
	}
}

func TestMonitorGateWaitsForTheLastLoadAndKeepsTheCaps(t *testing.T) {
	h, _ := newPipelineFixture(t)
	mem, starts := newMemHealth(), &recordStarts{}
	index, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = index
	h.deps.Health, h.deps.Home.Brain = HealthDeps{Store: mem, MonitorJob: "ceap-t-monitor"}, starts
	s := NewServer(config.Config{Stage: "dev"}, h.deps)
	ctx := context.Background()
	for _, at := range []string{"2026-12-16T01:00:00Z", "2026-12-16T01:05:00Z"} {
		if err := s.MonitorGate(ctx, MonitorGateEvent{Dataset: "shop_orders", Version: 2, ReadyAt: at, Phase: "mark"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.MonitorGate(ctx, MonitorGateEvent{Dataset: "shop_orders", Version: 2, ReadyAt: "2026-12-16T01:00:00Z", Phase: "start"})
	if len(starts.jobs) != 0 {
		t.Fatalf("an older load started a run: %v", starts.jobs)
	}
	for range 3 {
		_ = s.MonitorGate(ctx, MonitorGateEvent{Dataset: "shop_orders", Version: 2, ReadyAt: "2026-12-16T01:05:00Z", Phase: "start"})
	}
	if len(starts.jobs) != 2 || !strings.Contains(mem.skip["shop_orders"], "2 monitor runs today") {
		t.Fatalf("starts %v skip %q", starts.jobs, mem.skip["shop_orders"])
	}
	mem.cost, mem.runs["shop_orders"] = 5.01, 0
	_ = s.MonitorGate(ctx, MonitorGateEvent{Dataset: "shop_orders", Version: 2, ReadyAt: "2026-12-16T01:05:00Z", Phase: "start"})
	if len(starts.jobs) != 2 || !strings.Contains(mem.skip["shop_orders"], "monthly monitor cap of 5.00 USD") {
		t.Fatalf("starts %v skip %q", starts.jobs, mem.skip["shop_orders"])
	}
}
