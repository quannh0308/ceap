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
	// Models are the family's passing outcome models, for the model rung.
	Models []Model
	// Enriched are the outside sources the family has loaded or started loading, by id.
	Enriched map[string]Enriched
	// Shop is whether the plan's rows are a shop's order lines, whose roles lead with the shop owner.
	Shop bool
}

// found is one question the grammar asked and answered, before it is scored.
type found struct {
	q       Question
	a       Answer
	lever   string
	support float64
	share   float64
	what    string
	auc     float64
	needs   []need
	// guidance is the program a guidance test proposes, with its pairs, power check and replay.
	guidance *Guidance
}

// Engine asks the questions of a family version and answers them from its cube.
func Engine(ctx context.Context, q readout.QueryRunner, in Ask) (Questions, error) {
	set := RolesOf(in.Plan, in.Shop)
	role, pick := PickRole(in.Plan.Shape, in.Role, set)
	goals := in.Goals
	if len(goals) == 0 && role.Goal != "" {
		goals = []string{role.Goal}
	}
	out := Questions{Dataset: in.Plan.Dataset, Version: in.Plan.Version, Shape: in.Plan.Shape, Role: role.ID, RolePick: pick,
		Roles: Roles(in.Plan.Shape, set), Goals: goals, CubeAt: in.State.At, Format: EngineFormat}
	m := &meter{q: q, cap: EngineCapUSD}
	g := grammar{m: m, p: in.Plan, rows: float64(in.State.Rows), hidden: in.Hidden, enriched: in.Enriched, notes: &notes{}}
	if len(goals) > 0 {
		g.goal = goals[0]
	}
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
	if err == nil {
		all = append(all, g.models(in.Models)...)
	}
	out.CostUSD, out.Queries = round(m.spent(), 4), m.queries
	if errors.Is(err, ErrOverCap) {
		out.Stopped, err = fmt.Sprintf("stopped at the %s USD cap after %d queries", fmtN(EngineCapUSD, 2), m.queries), nil
	}
	if err != nil {
		return Questions{}, err
	}
	out.Asked = score(all, role, in.Plan.Shape, goals, m.spent()/float64(max(m.queries, 1)))
	addProposals(&out, all, in, g.notes)
	return out, nil
}

// addProposals puts on a run the sources its ranked questions need, the need checks, the inputs it read and the
// guidance plan a guidance test proposes.
func addProposals(out *Questions, all []found, in Ask, n *notes) {
	needs := map[string][]need{}
	for i := range all {
		needs[all[i].q.ID] = all[i].needs
		if all[i].guidance != nil {
			out.Guidance = all[i].guidance
		}
	}
	var cannot []string
	out.Enrichments, cannot = propose(out.Asked, needs, in.Enriched, n.months, in.Plan.Shape)
	out.Cannot = append(out.Cannot, cannot...)
	out.Checks = n.checks
	out.Inputs = Fingerprint(in.Enriched, in.Models)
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
		rung := fmt.Sprintf("%s rung %.1f", methodWords(q.Method), base)
		if q.Method == MethodModel {
			base = round(base*skill(f.auc), 3)
			rung = fmt.Sprintf("model rung 0.3 times %.2f for AUC %.2f", skill(f.auc), f.auc)
		}
		switch {
		case f.a.Strength == StrengthProven:
			base = 1
		case q.Readiness == NeedsEnrichment || q.Readiness == CannotAnswer:
			base = 0.1
		}
		s := supportOf(f.support)
		q.Confidence = round(base*s, 3)
		q.Why[1] = fmt.Sprintf("confidence %.2f: %s, scaled %.2f for %s rows", q.Confidence, rung, s, count(f.support))
		q.Actionability, q.Why[2] = role.can(shape, f.lever)
		q.Lever = f.lever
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
