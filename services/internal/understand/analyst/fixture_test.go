package analyst

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func taxiScope() *askceap.Scope {
	return &askceap.Scope{
		Family: "nyc_yellow", Unit: "ops",
		Tables: []askceap.Table{
			{Name: "ds_nyc_yellow__cube", Dataset: "nyc_yellow", Version: 2, Cube: true, Shape: "trip", Noun: "rides",
				Measures: []string{"fare_amount", "trip_distance"},
				Columns: []askceap.Column{{Name: "place", Words: "pickup zone", Type: "string"}, {Name: "day_type", Type: "string", Values: []string{"weekday", "weekend"}},
					{Name: "extra", Type: "string", Values: []string{"day", "night", "other"}}, {Name: "hour", Type: "int"}}},
			{Name: "ds_nyc_yellow", Dataset: "nyc_yellow", Version: 2, Noun: "rides", Bytes: 30 << 40,
				Columns: []askceap.Column{{Name: "fare_amount", Type: "double", Distinct: 5000}, {Name: "pickup_datetime", Type: "timestamp", Time: true},
					{Name: "rider_email", Type: "string", Hidden: true}, {Name: "medallion__h", Type: "string", Hidden: true}}},
		},
	}
}

func cardScope(family string) *askceap.Scope {
	return &askceap.Scope{
		Family: family, Unit: "risk",
		Tables: []askceap.Table{{Name: "ds_" + family + "__cube", Dataset: family, Version: 3, Cube: true, Shape: "transaction", Noun: "transactions",
			Measures: []string{"amount"}, Counts: []string{"outcome"},
			Columns: []askceap.Column{{Name: "kind", Type: "string", Values: []string{"type"}}, {Name: "band", Type: "string", Values: []string{"low", "high"}}, {Name: "hour", Type: "int"}}}},
	}
}

func logScope() *askceap.Scope {
	return &askceap.Scope{
		Family: "hdfs_1b", Unit: "sre",
		Tables: []askceap.Table{{Name: "ds_hdfs_1b__cube", Dataset: "hdfs_1b", Version: 1, Cube: true, Shape: "log", Noun: "lines",
			Columns: []askceap.Column{{Name: "kind", Type: "string", Values: []string{"INFO", "WARN", "ERROR"}}, {Name: "hour", Type: "int"}}}},
	}
}

// fakeRunner answers a query by its exact SQL, else by the first rule whose every part the SQL holds.
type fakeRunner struct {
	mu      sync.Mutex
	exact   map[string][][]string
	rules   []rule
	started []askceap.Job
	fail    error
	pending bool
}

type rule struct {
	parts []string
	rows  [][]string
}

func newRunner() *fakeRunner { return &fakeRunner{exact: map[string][][]string{}} }

func (f *fakeRunner) on(rows [][]string, parts ...string) {
	f.rules = append(f.rules, rule{parts, rows})
}

func (f *fakeRunner) Start(_ context.Context, j askceap.Job) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	f.started = append(f.started, j)
	return fmt.Sprint(len(f.started) - 1), nil
}

func (f *fakeRunner) Poll(_ context.Context, id string) (rows [][]string, scanned int64, done bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending {
		return nil, 0, false, nil
	}
	var i int
	_, _ = fmt.Sscan(id, &i)
	sqlText := f.started[i].SQL
	if r, ok := f.exact[sqlText]; ok {
		return r, 1 << 20, true, nil
	}
	for _, r := range f.rules {
		if holdsAll(sqlText, r.parts) {
			return r.rows, 1 << 20, true, nil
		}
	}
	return nil, 0, true, errors.New("TABLE_NOT_FOUND")
}

func holdsAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// series registers the yearly rows of a plan: one row per key with a value and a row count.
func (f *fakeRunner) series(t *testing.T, s *askceap.Scope, p askceap.Plan, rows ...[]string) {
	t.Helper()
	c, err := askceap.Check(s, (&Checker{Scope: s}).timeSeries(p))
	if err != nil {
		t.Fatalf("check the fixture plan: %v", err)
	}
	f.exact[askceap.Render(&c).SQL] = rows
}

type fakeBudget struct {
	refuse   error
	aiRefuse error
	reserved int
	settled  int
	spent    float64
}

func (b *fakeBudget) Reserve(_ context.Context, _, _ string, _ float64) (string, error) {
	if b.refuse != nil {
		return "", b.refuse
	}
	b.reserved++
	return fmt.Sprintf("r%d", b.reserved), nil
}

func (b *fakeBudget) Settle(_ context.Context, _ string, _ float64) error { b.settled++; return nil }

func (b *fakeBudget) CheckAI(_ context.Context, _ string, _ float64) error { return b.aiRefuse }

func (b *fakeBudget) SpendAI(_ context.Context, _ string, usd float64) error {
	b.spent += usd
	return nil
}

type fakeModel struct {
	replies []string
	users   []string
}

func (m *fakeModel) Converse(_ context.Context, _, user string) (text string, costUSD float64, err error) {
	m.users = append(m.users, user)
	if len(m.users) > len(m.replies) {
		return "", 0, errors.New("no reply")
	}
	return m.replies[len(m.users)-1], 0.02, nil
}

type fakeStore struct{ objects map[string][]byte }

func (s *fakeStore) Put(_ context.Context, key string, body []byte) error {
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = body
	return nil
}

type fakeCurated map[string]Outcome

func (c fakeCurated) ReadCurated(_ context.Context, _, name string) (Outcome, bool, error) {
	o, ok := c[name]
	return o, ok, nil
}

func checker(s *askceap.Scope, r *fakeRunner) *Checker {
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	return &Checker{Scope: s, Runner: r, Budget: &fakeBudget{}, Cut: "2015-07-01",
		Now:   func() time.Time { return now },
		Sleep: func(context.Context, time.Duration) error { now = now.Add(time.Minute); return nil }}
}

func yearPlan(table, grain string, filters ...askceap.Filter) askceap.Plan {
	return askceap.Plan{Table: table, Grain: grain, Measures: []askceap.Measure{{Name: "rides", Measure: "rows"}},
		Groups: []string{"year"}, Filters: filters, Limit: 10}
}

func eq(col string, v any) askceap.Filter { return askceap.Filter{Column: col, Op: "=", Value: v} }

func from(col, v string) askceap.Filter { return askceap.Filter{Column: col, Op: ">=", Value: v} }

func snapshotScope() *askceap.Scope {
	return &askceap.Scope{
		Family: "telco", Unit: "care",
		Tables: []askceap.Table{{Name: "ds_telco__cube", Dataset: "telco", Version: 1, Cube: true, Shape: "snapshot", Noun: "customers",
			Columns: []askceap.Column{{Name: "kind", Type: "string"}}}},
	}
}
