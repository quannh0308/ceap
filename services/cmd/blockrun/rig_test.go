package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/program"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var testNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

type fakeLake struct {
	s3      *recipetest.S3
	answer  func(q string) ([][]string, error)
	mu      sync.Mutex
	queries []string
}

func (l *fakeLake) Query(_ context.Context, q string) ([][]string, error) {
	l.mu.Lock()
	l.queries = append(l.queries, q)
	l.mu.Unlock()
	if l.answer == nil {
		return nil, nil
	}
	return l.answer(q)
}

func (l *fakeLake) QueryPersonal(ctx context.Context, q string) ([][]string, error) {
	return l.Query(ctx, q)
}

func (l *fakeLake) PutJSON(ctx context.Context, key string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = l.s3.PutObject(ctx, &s3.PutObjectInput{Key: aws.String(key), Body: bytes.NewReader(body)})
	return err
}

func (l *fakeLake) GetJSON(ctx context.Context, key string, v any) error {
	out, err := l.s3.GetObject(ctx, &s3.GetObjectInput{Key: aws.String(key)})
	if err != nil {
		return err
	}
	body, err := io.ReadAll(out.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// memBudgets keeps the arbiter's counters and actions in memory, as DynamoBudgets keeps them in the state table.
type memBudgets struct {
	mu      sync.Mutex
	used    map[string]int
	actions map[string]store.Action
}

func (m *memBudgets) Reserve(_ context.Context, r arbiter.Reservation) (arbiter.Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a, ok := m.actions[r.Action.ActionID]; ok {
		return arbiter.Outcome{Exists: true, Status: a.Status}, nil
	}
	for _, k := range r.Keys {
		if m.used[k.PK+r.Day] >= k.Cap {
			return arbiter.Outcome{Full: k.PK}, nil
		}
	}
	for _, k := range r.Keys {
		m.used[k.PK+r.Day]++
	}
	m.actions[r.Action.ActionID] = r.Action
	return arbiter.Outcome{OK: true}, nil
}

func (m *memBudgets) Defer(_ context.Context, a store.Action) (arbiter.Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.actions[a.ActionID] = a
	return arbiter.Outcome{OK: true}, nil
}

func (m *memBudgets) Preempt(context.Context, string, []arbiter.BudgetKey, store.Action) (bool, error) {
	return false, nil
}

func (m *memBudgets) Release(_ context.Context, day string, keys []arbiter.BudgetKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		if m.used[k.PK+day] > 0 {
			m.used[k.PK+day]--
		}
	}
	return nil
}

func (m *memBudgets) ListRunActions(_ context.Context, runID string) ([]store.Action, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Action
	for j := range m.actions {
		a := m.actions[j]
		if a.RunID == runID {
			out = append(out, a)
		}
	}
	return out, nil
}

// execute is the fake executor: every allowed action of the run is delivered, or failed when fail names it.
func (m *memBudgets) execute(runID string, fail map[string]bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	failed := 0
	for id := range m.actions {
		a := m.actions[id]
		if a.RunID != runID || a.Status != store.StatusAllowed {
			continue
		}
		a.Status, a.ExecutedAt = store.StatusExecuted, testNow
		if fail[a.Subject] {
			a.Status, a.Reason = store.StatusFailed, "delivery_failed"
			failed++
		}
		m.actions[id] = a
	}
	return failed
}

type memRuns struct{ runs map[string]store.Run }

func (m *memRuns) PutRun(_ context.Context, r store.Run) error { m.runs[r.RunID] = r; return nil }

type memPrograms struct{ versions map[string]program.Version }

func (m *memPrograms) GetProgramVersion(_ context.Context, id string, v int) (program.Version, error) {
	p, ok := m.versions[fmt.Sprintf("%s#%d", id, v)]
	if !ok {
		return program.Version{}, program.ErrProgramNotFound
	}
	return p, nil
}

func (m *memPrograms) PutProgramVersion(_ context.Context, v program.Version) error {
	m.versions[fmt.Sprintf("%s#%d", v.ID, v.Version)] = v
	return nil
}

type memExecutors struct{ connected map[string]bool }

func (m *memExecutors) GetExecutorConfig(_ context.Context, programID, kind string) (store.ExecutorConfig, error) {
	if !m.connected[programID] {
		return store.ExecutorConfig{}, store.ErrExecutorNotConnected
	}
	return store.ExecutorConfig{ProgramID: programID, Kind: kind, Route: &store.RouteConfig{Enabled: true}}, nil
}

type memBuckets struct{ b map[string]store.Bucket }

func (m *memBuckets) ReadBucket(_ context.Context, id string) (store.Bucket, error) {
	return m.b[id], nil
}

func (m *memBuckets) WriteBucket(_ context.Context, id string, next, _ store.Bucket) (bool, error) {
	next.Found = true
	m.b[id] = next
	return true, nil
}

type memOptOuts struct{ out map[string]bool }

func (m *memOptOuts) FindOptedOut(_ context.Context, _ string, keys []string) (map[string]bool, error) {
	got := map[string]bool{}
	for _, k := range keys {
		if m.out[k] {
			got[k] = true
		}
	}
	return got, nil
}

type rig struct {
	r        *runner.Runner
	store    *mr.Store
	lake     *fakeLake
	budgets  *memBudgets
	exec     *memExecutors
	optOuts  *memOptOuts
	invokes  int
	failOnce map[string]bool
	failCost time.Duration
	lakeKeys []string
	lakeErr  error
	sleeps   []time.Duration
	restore  func()
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := newRigQuiet()
	t.Cleanup(g.restore)
	return g
}

func newRigQuiet() *rig {
	db, objects := recipetest.NewDB(), &recipetest.S3{}
	st := mr.NewStore(db, objects, "state", "artifacts")
	secrets := mr.NewArmSecrets(&recipetest.Secrets{Values: map[string]string{}}, "dev")
	g := &rig{store: st, lake: &fakeLake{s3: objects}, budgets: &memBudgets{used: map[string]int{}, actions: map[string]store.Action{}},
		exec: &memExecutors{connected: map[string]bool{}}, optOuts: &memOptOuts{out: map[string]bool{}}}
	g.r = runner.New(runner.Deps{Store: st, Objects: objects, Bucket: "artifacts", Secrets: secrets, Metrics: &recipetest.Metrics{}, Stage: "dev", Handlers: Handlers(),
		Now: func() time.Time { return testNow }})
	old := world
	clock := testNow
	world = &World{Lake: g.lake, Now: func() time.Time { return clock }, Send: &SendDeps{OptOuts: g.optOuts, Lists: recipelists.New(db, "state"),
		Budgets: g.budgets, Actions: g.budgets, Runs: &memRuns{runs: map[string]store.Run{}}, Programs: &memPrograms{versions: map[string]program.Version{}},
		Executors: g.exec, Buckets: &memBuckets{b: map[string]store.Bucket{}}, Moves: st,
		Sleep: func(_ context.Context, d time.Duration) error {
			g.sleeps, clock = append(g.sleeps, d), clock.Add(d)
			return nil
		},
		Invoke: func(_ context.Context, payload []byte) error {
			g.invokes++
			var in struct{ RunID string }
			_ = json.Unmarshal(payload, &in)
			clock = clock.Add(time.Duration(g.budgets.execute(in.RunID, g.failOnce)) * g.failCost)
			return nil
		},
		StartLists: func(_ context.Context, key string) (string, error) {
			g.lakeKeys = append(g.lakeKeys, key)
			return "jr_" + key, g.lakeErr
		}}}
	world.setupOnce.Do(func() {})
	g.restore = func() { world = old }
	return g
}

func loadRecipe(t *testing.T, name string) mr.Recipe {
	t.Helper()
	raw, err := os.ReadFile("../../internal/models/modelrecipe/testdata/recipes/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (g *rig) live(t *testing.T, rec mr.Recipe, pairs []mr.Pair) {
	t.Helper()
	if err := g.liveQuiet(rec); err != nil {
		t.Fatal(err)
	}
	if pairs != nil {
		if err := g.store.PutPairs(context.Background(), rec.RecipeID, 1, pairs); err != nil {
			t.Fatal(err)
		}
	}
}

func (g *rig) liveQuiet(rec mr.Recipe) error {
	ctx := context.Background()
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		return err
	}
	if err := g.store.PutModel(ctx, rec.RecipeID, mr.Model{Version: 1, RecipeVersion: 1, Ref: rec.RecipeID, Passed: true}); err != nil {
		return err
	}
	_, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: rec.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"})
	return err
}

type result struct {
	state string
	err   error
	carry map[string]string
}

func (g *rig) drive(t *testing.T, in mr.FlowInput) result {
	t.Helper()
	res := g.driveQuiet(in)
	if res.state == "broken" {
		t.Fatal(res.err)
	}
	g.checkResults(t, res)
	return res
}

// checkResults is the contract every block output keeps in every flow test: a passed block says its result, and the
// shared wording layer leaves no raw id, key or ISO time in it.
func (g *rig) checkResults(t *testing.T, res result) {
	t.Helper()
	for block, key := range res.carry {
		var env runner.Envelope
		if err := g.lake.GetJSON(context.Background(), key, &env); err != nil || env.State != mr.RunPassed {
			continue
		}
		if strings.TrimSpace(env.Sentence) == "" {
			t.Errorf("the %s block passed with no result sentence", block)
		}
		if leaks := plain.Leaks(plain.Text(env.Sentence)); len(leaks) > 0 {
			t.Errorf("the %s block's result reads raw words %v: %q", block, leaks, plain.Text(env.Sentence))
		}
	}
}

func (g *rig) driveQuiet(in mr.FlowInput) result {
	ctx := context.Background()
	exec := "exec-" + in.RunID
	start, err := g.r.Handle(ctx, runner.Request{Op: "start", Input: in, Execution: exec})
	if err != nil {
		return result{state: "refused", err: err}
	}
	carry := start.Carry
	for _, block := range start.Blocks[start.Start:] {
		prep, err := g.r.Handle(ctx, runner.Request{Op: "prepare", Input: start.Input, Block: block, Carry: carry, Execution: exec})
		if err != nil {
			return result{state: mr.RunFailed, err: err, carry: carry}
		}
		if prep.Kind == runner.KindCarried {
			carry = prep.Carry
			continue
		}
		res, err := g.r.Handle(ctx, runner.Request{Op: "run", Input: start.Input, Block: block, Carry: carry, Execution: exec})
		if err != nil {
			raw, _ := json.Marshal(map[string]string{"Error": "BlockPermanent", "Cause": err.Error()})
			_, _ = g.r.Handle(ctx, runner.Request{Op: "finish", Input: start.Input, Execution: exec, State: mr.RunFailed, Error: raw})
			return result{state: mr.RunFailed, err: err, carry: carry}
		}
		carry = res.Carry
		if res.Waiting != "" {
			if _, err := g.r.Handle(ctx, runner.Request{Op: "park", Input: start.Input, Block: block, Execution: exec, State: res.Waiting, Carry: carry}); err != nil {
				return result{state: "broken", err: err}
			}
			return result{state: "parked", carry: carry}
		}
	}
	if _, err := g.r.Handle(ctx, runner.Request{Op: "finish", Input: start.Input, Execution: exec, State: mr.RunPassed, Carry: carry}); err != nil {
		return result{state: "broken", err: err}
	}
	return result{state: mr.RunPassed, carry: carry}
}

func (g *rig) output(t *testing.T, key string) runner.Envelope {
	t.Helper()
	var env runner.Envelope
	if err := g.lake.GetJSON(context.Background(), key, &env); err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return env
}

func (g *rig) units(t *testing.T, env runner.Envelope, field string) []Unit {
	t.Helper()
	u, err := readUnits(context.Background(), env.Data, field)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func scoreRun(rec mr.Recipe, run, mode string) mr.FlowInput {
	return mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowScore, RecipeVersion: 1, ModelVersion: 1, RunID: run, RunDay: "2026-12-21", Mode: mode, Trigger: mr.TriggerManual}
}

func isQuery(q, part string) bool { return strings.Contains(q, part) }

var errNoTable = errors.New("TABLE_NOT_FOUND: the table does not exist")

func personRecipe(t interface{ Fatal(...any) }, id, approve, sendKind string) mr.Recipe {
	raw, err := os.ReadFile("../../internal/models/modelrecipe/testdata/recipes/retail-repeat-buyers.json")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	rec.RecipeID, rec.Approve = id, approve
	rec.Blocks[mr.BlockSend] = mr.Block{Source: "default", Version: 1, Settings: []byte(fmt.Sprintf(`{"kind":%q,"route":"owner-webhook"}`, sendKind))}
	return rec
}
