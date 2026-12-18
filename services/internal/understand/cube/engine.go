package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	usdPerTB       = 5.0
	minBilledBytes = 10 * 1000 * 1000
	bytesPerTB     = 1e12
)

// ErrOverCap is a question run that would pass its cost cap.
var ErrOverCap = errors.New("the question engine stopped at its cost cap")

// ScannedRunner is a query runner that also says how many bytes a query scanned.
type ScannedRunner interface {
	RunQueryScanned(ctx context.Context, sql string) ([]readout.Row, int64, error)
}

// meter runs the engine's cube queries, counts what they cost at Athena's price and refuses a query once the run
// has spent its cap.
type meter struct {
	q       readout.QueryRunner
	mu      sync.Mutex
	usd     float64
	queries int
	cap     float64
}

func (m *meter) RunQuery(ctx context.Context, sqlText string, params []string) ([]readout.Row, error) {
	m.mu.Lock()
	over := m.usd >= m.cap
	m.mu.Unlock()
	if over {
		return nil, ErrOverCap
	}
	var rows []readout.Row
	var scanned int64
	var err error
	if s, ok := m.q.(ScannedRunner); ok && params == nil {
		rows, scanned, err = s.RunQueryScanned(ctx, sqlText)
	} else {
		rows, err = m.q.RunQuery(ctx, sqlText, params)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queries++
	m.usd += float64(max(scanned, minBilledBytes)) / bytesPerTB * usdPerTB
	return rows, err
}

func (m *meter) spent() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usd
}

// Ask is one engine run: the plan of the family's story member, the role and the goals it serves.
type Ask struct {
	Plan  Plan
	State State
	Role  string
	Goals []string
	// Hidden are columns no question may use as a dimension: personal or sensitive columns.
	Hidden []string
}

// found is one question the grammar asked and answered, before it is scored.
type found struct {
	q       Question
	a       Answer
	lever   string
	support float64
	share   float64
	what    string
}

// Engine asks the questions of a family version and answers them from its cube.
func Engine(ctx context.Context, q readout.QueryRunner, in Ask) (Questions, error) {
	role, pick := PickRole(in.Plan.Shape, in.Role)
	goals := in.Goals
	if len(goals) == 0 && role.Goal != "" {
		goals = []string{role.Goal}
	}
	out := Questions{Dataset: in.Plan.Dataset, Version: in.Plan.Version, Shape: in.Plan.Shape, Role: role.ID, RolePick: pick,
		Roles: Roles(in.Plan.Shape), Goals: goals, CubeAt: in.State.At, Format: EngineFormat}
	m := &meter{q: q, cap: EngineCapUSD}
	g := grammar{m: m, p: in.Plan, rows: float64(in.State.Rows), hidden: in.Hidden}
	var all []found
	var err error
	switch in.Plan.Shape {
	case ShapeTrip:
		all, out.Cannot, err = g.trip(ctx)
	case ShapeSnapshot:
		all, out.Cannot, err = g.snapshot(ctx)
	case ShapeTransaction:
		all, out.Cannot, err = g.transaction(ctx)
	case ShapeLog:
		all, out.Cannot, err = g.log(ctx)
	}
	out.CostUSD, out.Queries = round(m.spent(), 4), m.queries
	if errors.Is(err, ErrOverCap) {
		out.Stopped, err = fmt.Sprintf("stopped at the %s USD cap after %d queries", fmtN(EngineCapUSD, 2), m.queries), nil
	}
	if err != nil {
		return Questions{}, err
	}
	out.Asked = score(all, role, in.Plan.Shape, goals, m.spent()/float64(max(m.queries, 1)))
	return out, nil
}

// support scales confidence by how many rows hold the answer: 1 at a million rows or more.
func supportOf(rows float64) float64 {
	if rows <= 1 {
		return 0
	}
	return math.Min(1, math.Log10(rows)/6)
}

var methodConfidence = map[string]float64{MethodAggregate: 0.3, MethodChange: 0.6, MethodModel: 0.3, MethodTest: 0.2}

// score gives each question its value, confidence and actionability with a reason each, and ranks them by the
// product, best first.
func score(all []found, role Role, shape string, goals []string, perQuery float64) []Asked {
	out := make([]Asked, 0, len(all))
	for i := range all {
		f := &all[i]
		q := &f.q
		q.Role, q.Shape = role.ID, shape
		if len(goals) > 0 {
			q.Goal = goals[0]
		}
		q.Value = round(math.Min(1, math.Max(0, f.share)), 3)
		q.Why[0] = fmt.Sprintf("value %.2f: covers %s", q.Value, f.what)
		base := methodConfidence[q.Method]
		switch {
		case f.a.Strength == StrengthProven:
			base = 1
		case q.Readiness == NeedsEnrichment || q.Readiness == CannotAnswer:
			base = 0.1
		}
		s := supportOf(f.support)
		q.Confidence = round(base*s, 3)
		q.Why[1] = fmt.Sprintf("confidence %.2f: %s rung %.1f, scaled %.2f for %s rows", q.Confidence, methodWords(q.Method), base, s, count(f.support))
		q.Actionability, q.Why[2] = role.can(shape, f.lever)
		q.Why[2] = fmt.Sprintf("actionability %.1f: %s", q.Actionability, q.Why[2])
		q.Score = round(q.Value*q.Confidence*q.Actionability, 4)
		q.CostUSD = round(perQuery*float64(max(len(f.a.SQL), 1)), 5)
		f.a.QuestionID = q.ID
		out = append(out, Asked{Question: *q, Answer: f.a})
	}
	slices.SortStableFunc(out, func(a, b Asked) int {
		return cmp.Or(cmp.Compare(b.Question.Score, a.Question.Score), strings.Compare(a.Question.ID, b.Question.ID))
	})
	for i := range out {
		out[i].Question.Rank = i + 1
	}
	return out
}

func methodWords(m string) string {
	switch m {
	case MethodChange:
		return "natural experiment"
	case MethodTest:
		return "holdout test"
	}
	return m
}
