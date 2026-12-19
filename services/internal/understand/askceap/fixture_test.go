package askceap

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

func taxiScope() *Scope {
	return &Scope{
		Family: "nyc_yellow", Unit: "ops", CubeAt: "2026-12-01T00:00:00Z", RuleHash: "r1", Fingerprint: "f1", DataDate: "2016-12-31",
		Tables: []Table{
			{Name: "ds_nyc_yellow__cube", Dataset: "nyc_yellow", Version: 2, Cube: true, Shape: "trip", Noun: "rides",
				Measures: []string{"fare_amount", "tip_amount", "trip_distance", "_duration"}, Counts: []string{"card", "cash"},
				Units: map[string]string{"fare_amount": "dollars", "tip_amount": "dollars", "trip_distance": "miles", "_duration": "seconds"},
				Columns: []Column{{Name: "place", Words: "pickup zone", Type: "string"}, {Name: "day_type", Words: "weekday or weekend", Type: "string", Values: []string{"weekday", "weekend"}},
					{Name: "extra", Words: "day or night", Type: "string", Values: []string{"day", "night", "other"}}, {Name: "hour", Type: "int"},
					{Name: "kind", Words: "column", Type: "string", Values: []string{"payment_type", "vendor_id"}}}},
			{Name: "ds_nyc_yellow", Dataset: "nyc_yellow", Version: 2, Noun: "rides", Rules: "c.\"fare_amount\" >= 0", Bytes: 30 << 30,
				Units: map[string]string{"fare_amount": "dollars"},
				Columns: []Column{{Name: "fare_amount", Type: "double", Distinct: 5000}, {Name: "payment_type", Type: "bigint", Distinct: 5},
					{Name: "vendor_id", Type: "string", Distinct: 3, Values: []string{"CMT", "VTS"}}, {Name: "pickup_datetime", Type: "timestamp", Time: true},
					{Name: "rider_email", Type: "string", Hidden: true}, {Name: "medallion__h", Type: "string", Hidden: true}}},
		},
		Lookups: []Lookup{{Name: JoinZones, Dataset: "taxi_zones", Version: 3, On: "place", Key: `CAST(CAST("location_id" AS bigint) AS varchar)`,
			Columns: []Column{{Name: "borough", Words: "pickup borough", Type: "string", Values: []string{"Manhattan", "Brooklyn", "Queens"}}, {Name: "zone", Type: "string", Values: []string{"Midtown Center", "JFK Airport"}}}}},
	}
}

func boroughPlan() Plan {
	return Plan{Table: "ds_nyc_yellow__cube", Grain: "place_day", Join: JoinZones, Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Groups: []string{"year"}, Filters: []Filter{{Column: "zones.borough", Op: "=", Value: "manhattan"}, {Column: "year", Op: "in", Value: []any{2016.0, 2015.0}}},
		Order: []Order{{Column: "year"}}, Limit: 10}
}

type fakeModel struct {
	mu      sync.Mutex
	replies []string
	calls   int
	prompts []string
}

func (f *fakeModel) Converse(_ context.Context, _, user string) (text string, cost float64, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, user)
	if f.calls >= len(f.replies) {
		return "", 0, fmt.Errorf("no reply %d", f.calls)
	}
	f.calls++
	return f.replies[f.calls-1], 0.001, nil
}

func planReply(p Plan) string {
	body, _ := json.Marshal(Reply{Kind: ReplyPlan, Plan: &p})
	return string(body)
}

type fakeRunner struct {
	mu      sync.Mutex
	answers func(sql string) [][]string
	started []string
	heavy   []bool
	pending int
}

func (f *fakeRunner) Start(_ context.Context, j Job) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, j.SQL)
	f.heavy = append(f.heavy, j.Heavy)
	return fmt.Sprintf("q%d", len(f.started)), nil
}

func (f *fakeRunner) Poll(_ context.Context, id string) (rows [][]string, scanned int64, done bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending > 0 {
		f.pending--
		return nil, 0, false, nil
	}
	var n int
	_, _ = fmt.Sscanf(id, "q%d", &n)
	return f.answers(f.started[n-1]), 1 << 20, true, nil
}

type fakeStore struct {
	answers map[string]Answer
	asks    map[string]Pending
	plans   map[string]Answer
}

func newFakeStore() *fakeStore {
	return &fakeStore{answers: map[string]Answer{}, asks: map[string]Pending{}, plans: map[string]Answer{}}
}

func (s *fakeStore) ReadAnswer(_ context.Context, f, key string) (Answer, bool, error) {
	a, ok := s.answers[f+key]
	return a, ok, nil
}

func (s *fakeStore) SaveAnswer(_ context.Context, f string, a *Answer) error {
	s.answers[f+a.Key] = *a
	return nil
}

func (s *fakeStore) ReadAsk(_ context.Context, f, id string) (Pending, bool, error) {
	p, ok := s.asks[f+id]
	return p, ok, nil
}

func (s *fakeStore) SaveAsk(_ context.Context, f string, p *Pending) error {
	s.asks[f+p.AskID] = *p
	return nil
}

func (s *fakeStore) ReadPlanAnswer(_ context.Context, f, key string) (Answer, bool, error) {
	a, ok := s.plans[f+key]
	return a, ok, nil
}

func (s *fakeStore) SavePlanAnswer(_ context.Context, f, key string, a *Answer) error {
	s.plans[f+key] = *a
	return nil
}

type fakeBudget struct {
	reserved map[string]float64
	settled  map[string]float64
	ai       float64
	refuse   bool
}

func (b *fakeBudget) Reserve(_ context.Context, _, kind string, usd float64) (string, error) {
	if b.refuse {
		return "", fmt.Errorf("over the limit")
	}
	b.reserved[kind] += usd
	return "res1", nil
}

func (b *fakeBudget) Settle(_ context.Context, id string, usd float64) error {
	b.settled[id] += usd
	return nil
}

func (b *fakeBudget) CheckAI(context.Context, string, float64) error { return nil }

func (b *fakeBudget) SpendAI(_ context.Context, _ string, usd float64) error {
	b.ai += usd
	return nil
}

type fakeKnowledge struct {
	entries []Entry
	written []Entry
	filters [][]string
}

func (k *fakeKnowledge) Retrieve(_ context.Context, _ string, datasets []string, n int) ([]Entry, error) {
	k.filters = append(k.filters, datasets)
	var out []Entry
	for i := range k.entries {
		if slices.Contains(datasets, k.entries[i].Meta.Dataset) && len(out) < n {
			out = append(out, k.entries[i])
		}
	}
	return out, nil
}

func (k *fakeKnowledge) Write(_ context.Context, es []Entry) error {
	k.written = append(k.written, es...)
	return nil
}

type rig struct {
	asker  *Asker
	model  *fakeModel
	runner *fakeRunner
	store  *fakeStore
	budget *fakeBudget
	kb     *fakeKnowledge
}

func newRig(replies ...string) *rig {
	r := &rig{model: &fakeModel{replies: replies}, store: newFakeStore(), budget: &fakeBudget{reserved: map[string]float64{}, settled: map[string]float64{}}, kb: &fakeKnowledge{}}
	r.runner = &fakeRunner{answers: boroughRows}
	n := 0
	clock := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	r.asker = &Asker{Model: r.model, Runner: r.runner, Store: r.store, Budget: r.budget, Knowledge: r.kb,
		Now: func() time.Time { clock = clock.Add(time.Second); return clock }, NewID: func() string { n++; return fmt.Sprintf("ask%d", n) },
		Sleep: func(context.Context, time.Duration) error { return nil }}
	return r
}

func boroughRows(sql string) [][]string {
	switch {
	case strings.Contains(sql, "count(*) AS hidden"):
		return [][]string{{"0"}}
	case strings.HasPrefix(sql, "SELECT substr"):
		return [][]string{{"2015", "137900000", "137900000"}, {"2016", "129487700", "129487700"}}
	}
	return [][]string{{"267387700", "267387700"}}
}

func call(text string) *Call {
	return &Call{Scope: taxiScope(), Allowed: []string{"nyc_yellow", "taxi_zones"}, Analyse: true, Request: Request{Text: text}}
}
